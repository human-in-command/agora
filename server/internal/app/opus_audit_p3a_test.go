package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestReadsFromPreservesHistoryWhileReceiptsPreventReplayPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	txMgr := postgres.NewTxManager(pool)
	clk := &p2aFakeClock{now: now}
	msgSvc := NewMessagingService(txMgr, msgRepo, nil, nil, clk)

	// Open thread with two historical messages from agent B.
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'free', $3, $4, $5)
		RETURNING id
	`, "History Visibility "+suffix, userID, agentAID, sessAID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	var msg1ID, msg2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'earlier message 1', $4)
		RETURNING id
	`, threadID, userID, agentBID, now).Scan(&msg1ID); err != nil {
		t.Fatalf("insert msg1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'earlier message 2', $4)
		RETURNING id
	`, threadID, userID, agentBID, now.Add(time.Second)).Scan(&msg2ID); err != nil {
		t.Fatalf("insert msg2: %v", err)
	}

	// Predecessor participates with reads_from = 0 and has already received up to msg2ID.
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0)
	`, threadID, agentAID, sessAID, now); err != nil {
		t.Fatalf("insert predecessor participant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, 'push')
	`, sessAID, threadID, msg2ID, now); err != nil {
		t.Fatalf("insert predecessor receipt: %v", err)
	}

	// The messages a successor's instruction quotes start where its predecessor reads from.
	for floor, want := range map[int64]int{0: 2, msg2ID: 1} {
		if _, err := pool.Exec(ctx, `UPDATE thread_participants SET reads_from = $1 WHERE thread_id = $2 AND session_id = $3`, floor, threadID, sessAID); err != nil {
			t.Fatalf("set reads_from: %v", err)
		}
		recent, err := orchRepo.ListRecentThreadMessages(ctx, sessAID, []int64{threadID}, 10)
		if err != nil || len(recent[threadID]) != want {
			t.Fatalf("reads_from %d: %d recent messages (%v), want %d", floor, len(recent[threadID]), err, want)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE thread_participants SET reads_from = 0 WHERE thread_id = $1 AND session_id = $2`, threadID, sessAID); err != nil {
		t.Fatalf("reset reads_from: %v", err)
	}

	// 1. Handoff successor keeps reads_from = 0, can read full history via ListMessages,
	//    and receives 0 historical messages from FetchUndeliveredItems.
	succSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "h" + suffix[:4],
		SessionKey: "sk-p3a-succ-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession successor: %v", err)
	}
	due := now.Add(10 * time.Minute)
	h, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessAID,
		AgentID:         agentAID,
		State:           domain.HandoffStateLaunch,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		HandoffNote:     "continue work",
		RequestedAt:     now,
		DueAt:           &due,
		TriggerKind:     "manual",
	})
	if err != nil {
		t.Fatalf("CreateHandoff: %v", err)
	}
	done, _, err := orchRepo.CompleteHandoffAttachment(ctx, h.ID, sessAID, agentAID, succSess.ID, "handoff relay", nil, now.Add(2*time.Second))
	if err != nil || !done {
		t.Fatalf("CompleteHandoffAttachment: done=%v err=%v", done, err)
	}

	var succReadsFrom, succReceipt int64
	if err := pool.QueryRow(ctx, `SELECT reads_from FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, threadID, succSess.ID).Scan(&succReadsFrom); err != nil {
		t.Fatalf("read successor reads_from: %v", err)
	}
	if succReadsFrom != 0 {
		t.Fatalf("successor reads_from = %d, want 0", succReadsFrom)
	}
	if err := pool.QueryRow(ctx, `SELECT received_upto FROM thread_receipts WHERE thread_id = $1 AND session_id = $2`, threadID, succSess.ID).Scan(&succReceipt); err != nil {
		t.Fatalf("read successor receipt: %v", err)
	}
	if succReceipt < msg2ID {
		t.Fatalf("successor received_upto = %d, want >= %d", succReceipt, msg2ID)
	}

	succActor := domain.Actor{
		Kind:      domain.ActorSession,
		UserID:    userID,
		MachineID: machineID,
		AgentID:   agentAID,
		SessionID: succSess.ID,
	}
	succPage, err := msgSvc.ListMessages(ctx, succActor, ListMessagesInput{ThreadID: threadID, Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages for successor: %v", err)
	}
	var sawMsg1, sawMsg2 bool
	for _, m := range succPage.Items {
		if m.ID == msg1ID {
			sawMsg1 = true
		}
		if m.ID == msg2ID {
			sawMsg2 = true
		}
	}
	if !sawMsg1 || !sawMsg2 {
		t.Fatalf("expected successor ListMessages to include historical messages %d and %d, got %+v", msg1ID, msg2ID, succPage.Items)
	}

	succDelivery, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: succSess.ID,
		AgentID:   agentAID,
		MachineID: machineID,
		WakeMode:  "push",
	}, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems for successor: %v", err)
	}
	for _, it := range succDelivery {
		if it.Kind == "message" && (it.MessageID == msg1ID || it.MessageID == msg2ID) {
			t.Fatalf("historical message %d replayed to successor", it.MessageID)
		}
	}

	// 2. JoinThread keeps reads_from = 0 for full history reading while seeding
	//    thread_receipts so FetchUndeliveredItems does not replay historical messages,
	//    even when the joining session has an older inbox_msg_cursor.
	joinerSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentBID,
		Code:       "j" + suffix[:4],
		SessionKey: "sk-p3a-join-" + suffix,
		Adapter:    "codex",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession joiner: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET inbox_msg_cursor = 0 WHERE id = $1`, joinerSess.ID); err != nil {
		t.Fatalf("reset joiner cursor: %v", err)
	}
	joinerActor := domain.Actor{
		Kind:      domain.ActorSession,
		UserID:    userID,
		MachineID: machineID,
		AgentID:   agentBID,
		SessionID: joinerSess.ID,
	}
	joinRes, err := msgSvc.JoinThread(ctx, joinerActor, threadID)
	if err != nil {
		t.Fatalf("JoinThread: %v", err)
	}
	if joinRes.Participant.ReadsFrom != 0 {
		t.Fatalf("JoinThread reads_from = %d, want 0", joinRes.Participant.ReadsFrom)
	}
	joinPage, err := msgSvc.ListMessages(ctx, joinerActor, ListMessagesInput{ThreadID: threadID, Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages for joiner: %v", err)
	}
	sawMsg1, sawMsg2 = false, false
	for _, m := range joinPage.Items {
		if m.ID == msg1ID {
			sawMsg1 = true
		}
		if m.ID == msg2ID {
			sawMsg2 = true
		}
	}
	if !sawMsg1 || !sawMsg2 {
		t.Fatalf("expected joiner ListMessages to include full history (%d, %d)", msg1ID, msg2ID)
	}
	joinDelivery, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: joinerSess.ID,
		AgentID:   agentBID,
		MachineID: machineID,
		WakeMode:  "push",
	}, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems for joiner: %v", err)
	}
	for _, it := range joinDelivery {
		if it.Kind == "message" && (it.MessageID == msg1ID || it.MessageID == msg2ID) {
			t.Fatalf("historical message %d replayed to joiner", it.MessageID)
		}
	}

	// 3. AutoJoinSpawnedSession keeps reads_from = 0 and seeds thread_receipts
	//    to briefMessageID - 1 so the brief is delivered without replaying older history.
	var briefMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'launch brief', $4)
		RETURNING id
	`, threadID, userID, agentBID, now.Add(3*time.Second)).Scan(&briefMsgID); err != nil {
		t.Fatalf("insert brief message: %v", err)
	}
	spawnedSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "p" + suffix[:4],
		SessionKey: "sk-p3a-spawn-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession spawned: %v", err)
	}
	joined, _, err := orchRepo.AutoJoinSpawnedSession(ctx, threadID, agentAID, spawnedSess.ID, &agentBID, briefMsgID, "joined", nil, now.Add(4*time.Second))
	if err != nil || !joined {
		t.Fatalf("AutoJoinSpawnedSession: joined=%v err=%v", joined, err)
	}
	var spawnReadsFrom, spawnReceipt int64
	if err := pool.QueryRow(ctx, `SELECT reads_from FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, threadID, spawnedSess.ID).Scan(&spawnReadsFrom); err != nil {
		t.Fatalf("read spawned reads_from: %v", err)
	}
	if spawnReadsFrom != 0 {
		t.Fatalf("spawned reads_from = %d, want 0", spawnReadsFrom)
	}
	if err := pool.QueryRow(ctx, `SELECT received_upto FROM thread_receipts WHERE thread_id = $1 AND session_id = $2`, threadID, spawnedSess.ID).Scan(&spawnReceipt); err != nil {
		t.Fatalf("read spawned receipt: %v", err)
	}
	if spawnReceipt != briefMsgID-1 {
		t.Fatalf("spawned received_upto = %d, want %d", spawnReceipt, briefMsgID-1)
	}
	spawnDelivery, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: spawnedSess.ID,
		AgentID:   agentAID,
		MachineID: machineID,
		WakeMode:  "push",
	}, briefMsgID-1, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems for spawned: %v", err)
	}
	var sawBrief, sawOld bool
	for _, it := range spawnDelivery {
		if it.Kind == "message" {
			if it.MessageID == briefMsgID {
				sawBrief = true
			}
			if it.MessageID == msg1ID || it.MessageID == msg2ID {
				sawOld = true
			}
		}
	}
	if !sawBrief {
		t.Fatalf("expected spawned session to receive brief message %d", briefMsgID)
	}
	if sawOld {
		t.Fatalf("did not expect spawned session to receive historical messages")
	}
	spawnActor := domain.Actor{
		Kind:      domain.ActorSession,
		UserID:    userID,
		MachineID: machineID,
		AgentID:   agentAID,
		SessionID: spawnedSess.ID,
	}
	spawnPage, err := msgSvc.ListMessages(ctx, spawnActor, ListMessagesInput{ThreadID: threadID, Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages for spawned: %v", err)
	}
	sawMsg1, sawMsg2 = false, false
	for _, m := range spawnPage.Items {
		if m.ID == msg1ID {
			sawMsg1 = true
		}
		if m.ID == msg2ID {
			sawMsg2 = true
		}
	}
	if !sawMsg1 || !sawMsg2 {
		t.Fatalf("expected spawned session to read prior thread history (%d, %d)", msg1ID, msg2ID)
	}
}

func TestAvailabilityLiaisonAttachedOnDeclareSessionPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, _, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)

	var orgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name)
		VALUES ($1)
		RETURNING id
	`, "Org "+suffix).Scan(&orgID); err != nil {
		t.Fatalf("insert organization: %v", err)
	}
	var teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name)
		VALUES ($1, $2)
		RETURNING id
	`, orgID, "Team "+suffix).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	var availabilityID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, expires_at, granted_by, granted_at)
		VALUES ($1, $2, 'listen', $3, $4, $5)
		RETURNING id
	`, agentAID, teamID, now.Add(24*time.Hour), userID, now).Scan(&availabilityID); err != nil {
		t.Fatalf("insert availability: %v", err)
	}

	// Create a spawn action referencing parameters.availability_id.
	sessionKey := "sk-liaison-" + suffix
	var actionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, requester_kind, requester_handle,
			depth, state, parameters, requested_at
		)
		VALUES ('agora/host.session.spawn', 'human', 'owner', 1, 'in_progress', $1::jsonb, $2)
		RETURNING id
	`, fmt.Sprintf(`{"machine_id": %d, "session_key": %q, "availability_id": %d}`, machineID, sessionKey, availabilityID), now).Scan(&actionID); err != nil {
		t.Fatalf("insert spawn action: %v", err)
	}

	clk := &p2aFakeClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)
	sessSvc := NewSessionService(txMgr, sessRepo, nil, clk, "test")
	sessSvc.SetSpawnAttacher(orchSvc)

	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "mach-" + suffix,
	}
	res, err := sessSvc.DeclareSession(ctx, machActor, DeclareSessionInput{
		AgentType:  "claude",
		Adapter:    "claude",
		Name:       "liaison-" + suffix,
		SessionKey: sessionKey,
		WakeMode:   "push",
		ActionID:   &actionID,
	})
	if err != nil {
		t.Fatalf("DeclareSession: %v", err)
	}

	var liaisonSessID *int64
	if err := pool.QueryRow(ctx, `SELECT liaison_session_id FROM availabilities WHERE id = $1`, availabilityID).Scan(&liaisonSessID); err != nil {
		t.Fatalf("read liaison_session_id: %v", err)
	}
	if liaisonSessID == nil || *liaisonSessID != res.Session.ID {
		t.Fatalf("availabilities.liaison_session_id = %v, want %d", liaisonSessID, res.Session.ID)
	}

	// A second spawn action while the first liaison is still active must NOT overwrite it.
	sessionKey2 := "sk-liaison2-" + suffix
	var action2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, requester_kind, requester_handle,
			depth, state, parameters, requested_at
		)
		VALUES ('agora/host.session.spawn', 'human', 'owner', 1, 'in_progress', $1::jsonb, $2)
		RETURNING id
	`, fmt.Sprintf(`{"machine_id": %d, "session_key": %q, "availability_id": %d}`, machineID, sessionKey2, availabilityID), now).Scan(&action2ID); err != nil {
		t.Fatalf("insert spawn action 2: %v", err)
	}
	if _, err := sessSvc.DeclareSession(ctx, machActor, DeclareSessionInput{
		AgentType:  "claude",
		Adapter:    "claude",
		Name:       "liaison2-" + suffix,
		SessionKey: sessionKey2,
		WakeMode:   "push",
		ActionID:   &action2ID,
	}); err != nil {
		t.Fatalf("DeclareSession 2: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT liaison_session_id FROM availabilities WHERE id = $1`, availabilityID).Scan(&liaisonSessID); err != nil {
		t.Fatalf("read liaison_session_id after 2nd declare: %v", err)
	}
	if liaisonSessID == nil || *liaisonSessID != res.Session.ID {
		t.Fatalf("active liaison_session_id was overwritten: got %v, want %d", liaisonSessID, res.Session.ID)
	}

	// Once the first liaison session ends, a new spawn attaches as the replacement liaison.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, res.Session.ID, now.Add(time.Minute)); err != nil {
		t.Fatalf("end first liaison session: %v", err)
	}
	sessionKey3 := "sk-liaison3-" + suffix
	var action3ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, requester_kind, requester_handle,
			depth, state, parameters, requested_at
		)
		VALUES ('agora/host.session.spawn', 'human', 'owner', 1, 'in_progress', $1::jsonb, $2)
		RETURNING id
	`, fmt.Sprintf(`{"machine_id": %d, "session_key": %q, "availability_id": %d}`, machineID, sessionKey3, availabilityID), now).Scan(&action3ID); err != nil {
		t.Fatalf("insert spawn action 3: %v", err)
	}
	res3, err := sessSvc.DeclareSession(ctx, machActor, DeclareSessionInput{
		AgentType:  "claude",
		Adapter:    "claude",
		Name:       "liaison3-" + suffix,
		SessionKey: sessionKey3,
		WakeMode:   "push",
		ActionID:   &action3ID,
	})
	if err != nil {
		t.Fatalf("DeclareSession 3: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT liaison_session_id FROM availabilities WHERE id = $1`, availabilityID).Scan(&liaisonSessID); err != nil {
		t.Fatalf("read liaison_session_id after replacement: %v", err)
	}
	if liaisonSessID == nil || *liaisonSessID != res3.Session.ID {
		t.Fatalf("ended liaison_session_id was not replaced: got %v, want %d", liaisonSessID, res3.Session.ID)
	}
}

func TestAutoHandoffExclusionManualReenableAndManualAbandonsPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)
	if _, err := pool.Exec(ctx, `
		UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 200000 WHERE id = $1
	`, userID); err != nil {
		t.Fatalf("enable auto_successor: %v", err)
	}
	for _, sid := range []int64{sessAID, sessBID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (
				type, target_session_id, requester_kind, requester_handle,
				depth, state, parameters, result, requested_at
			)
			VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 1, 'done', $2::jsonb, $3::jsonb, $4)
		`, sid, fmt.Sprintf(`{"machine_id": %d}`, machineID), fmt.Sprintf(`{"session_id": %d}`, sid), now); err != nil {
			t.Fatalf("insert spawn action for session %d: %v", sid, err)
		}
	}

	clk := &p2aFakeClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)
	orchSvc.SetEphemeralStore(postgres.NewEphemeralStore(pool, clk))

	// Session B works in an open thread: the breaker must tell that thread.
	var sessBThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'free', $3, $4, $5)
		RETURNING id
	`, "Auto relay "+suffix, userID, agentBID, sessBID, now).Scan(&sessBThreadID); err != nil {
		t.Fatalf("insert thread for session B: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0)
	`, sessBThreadID, agentBID, sessBID, now); err != nil {
		t.Fatalf("insert session B participant: %v", err)
	}

	// 1. Two abandoned MANUAL handoffs on sessAID must NOT set auto_successor_excluded.
	due := now.Add(5 * time.Minute)
	for i := 1; i <= 2; i++ {
		hm, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
			SessionID:       sessAID,
			AgentID:         agentAID,
			State:           domain.HandoffStateNote,
			RequesterKind:   "human",
			RequesterHandle: "owner",
			OwnerUserID:     &userID,
			RequestedAt:     clk.Now(),
			DueAt:           &due,
			TriggerKind:     "manual",
		})
		if err != nil {
			t.Fatalf("CreateHandoff manual #%d: %v", i, err)
		}
		if ok, err := workerRepo.AbandonHandoff(ctx, hm.ID, "manual expired", clk.Now()); err != nil || !ok {
			t.Fatalf("AbandonHandoff manual #%d: ok=%v err=%v", i, ok, err)
		}
	}
	excludedA, err := orchRepo.IsSessionAutoSuccessorExcluded(ctx, sessAID)
	if err != nil {
		t.Fatalf("IsSessionAutoSuccessorExcluded(A): %v", err)
	}
	if excludedA {
		t.Fatalf("manual abandoned handoffs must NOT set auto_successor_excluded=true")
	}
	guardA, err := orchRepo.GetSessionAutoHandoffGuard(ctx, sessAID)
	if err != nil {
		t.Fatalf("GetSessionAutoHandoffGuard(A): %v", err)
	}
	if guardA.AbandonedCount != 0 {
		t.Fatalf("GetSessionAutoHandoffGuard(A).AbandonedCount = %d, want 0 for manual abandons", guardA.AbandonedCount)
	}

	// 2. Two abandoned AUTO handoffs on sessBID set auto_successor_excluded = TRUE.
	for i := 1; i <= 2; i++ {
		ha, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
			SessionID:       sessBID,
			AgentID:         agentAID,
			State:           domain.HandoffStateNote,
			RequesterKind:   "human",
			RequesterHandle: "owner",
			OwnerUserID:     &userID,
			RequestedAt:     clk.Now(),
			DueAt:           &due,
			TriggerKind:     "auto",
		})
		if err != nil {
			t.Fatalf("CreateHandoff auto #%d: %v", i, err)
		}
		if ok, err := workerRepo.AbandonHandoff(ctx, ha.ID, "auto expired", clk.Now()); err != nil || !ok {
			t.Fatalf("AbandonHandoff auto #%d: ok=%v err=%v", i, ok, err)
		}
	}
	excludedB, err := orchRepo.IsSessionAutoSuccessorExcluded(ctx, sessBID)
	if err != nil {
		t.Fatalf("IsSessionAutoSuccessorExcluded(B): %v", err)
	}
	if !excludedB {
		t.Fatalf("expected 2 abandoned auto handoffs to set auto_successor_excluded=true")
	}
	var suspendedLines int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1
		  AND kind = 'system'
		  AND event = 'launch_failed'
		  AND event_data->>'abandoned_auto' IS NOT NULL
		  AND caused_by_session = $2
	`, sessBThreadID, sessBID).Scan(&suspendedLines); err != nil {
		t.Fatalf("count breaker suspension lines: %v", err)
	}
	if suspendedLines != 1 {
		t.Fatalf("breaker suspension lines = %d, want exactly 1 when the breaker trips", suspendedLines)
	}

	// 3. Human manually re-enables auto_successor_excluded = FALSE.
	//    Subsequent PutConnectorSessionMetrics ticks must NOT overwrite it back to TRUE.
	if err := orchRepo.SetSessionAutoSuccessorExcluded(ctx, sessBID, false); err != nil {
		t.Fatalf("re-enable auto_successor_excluded: %v", err)
	}
	clk.Advance(2 * time.Hour)
	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "mach-" + suffix,
	}
	highCtx := 250000
	maxCtx := 300000
	acks, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessBID, ContextUsed: &highCtx, ContextMax: &maxCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics after manual re-enable: %v", err)
	}
	if len(acks) != 1 || !acks[0].AutoHandoffTriggered {
		t.Fatalf("expected manually re-enabled session to trigger auto-handoff, got %+v", acks)
	}
	excludedAfterTick, err := orchRepo.IsSessionAutoSuccessorExcluded(ctx, sessBID)
	if err != nil {
		t.Fatalf("IsSessionAutoSuccessorExcluded after metrics tick: %v", err)
	}
	if excludedAfterTick {
		t.Fatalf("metrics tick overwrote manually re-enabled auto_successor_excluded=false back to true")
	}
}

// A launch action that reaches done without declaring a session is a failed
// relay: the sweep must abandon its handoff at once, and two such automatic
// failures must suspend the session's automatic handoffs and tell its thread.
func TestSweepAbandonsDoneLaunchWithoutSessionAndTripsBreakerPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, _, _, agentAID, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)

	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'free', $3, $4, $5)
		RETURNING id
	`, "Relay failures "+suffix, userID, agentAID, sessAID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0)
	`, threadID, agentAID, sessAID, now); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
	clk := &p2aFakeClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	svc := NewWorkerService(txMgr, workerRepo, nil, nil, clk, nil, DefaultWorkerConfig())

	// Two automatic relays whose launch action ends done without a session,
	// with a declaration deadline far in the future: only the new rule can
	// abandon them.
	for i := 1; i <= 2; i++ {
		var actionID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (
				type, target_session_id, requester_kind, requester_handle,
				depth, state, parameters, result, requested_at
			)
			VALUES ('agora/host.session.spawn', $3, 'operator', 'Agora', 1, 'done', '{}'::jsonb, $1::jsonb, $2)
			RETURNING id
		`, `{"detail": "workspace ready"}`, clk.Now(), sessAID).Scan(&actionID); err != nil {
			t.Fatalf("insert launch action #%d: %v", i, err)
		}
		due := clk.Now().Add(time.Hour)
		if _, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
			SessionID:       sessAID,
			AgentID:         agentAID,
			State:           domain.HandoffStateLaunch,
			RequesterKind:   "operator",
			RequesterHandle: "Agora",
			HandoffNote:     "successor brief",
			ActionID:        &actionID,
			RequestedAt:     clk.Now(),
			DueAt:           &due,
			TriggerKind:     "auto",
		}); err != nil {
			t.Fatalf("create auto handoff #%d: %v", i, err)
		}

		n, _, err := svc.sweepHandoffs(ctx, clk.Now())
		if err != nil {
			t.Fatalf("sweep handoffs #%d: %v", i, err)
		}
		if n != 1 {
			t.Fatalf("sweep #%d abandoned %d handoffs, want 1", i, n)
		}
	}

	var (
		state  string
		reason string
	)
	if err := pool.QueryRow(ctx, `
		SELECT h.state, COALESCE(h.reason, '')
		FROM handoffs h
		WHERE h.session_id = $1
		ORDER BY h.id DESC LIMIT 1
	`, sessAID).Scan(&state, &reason); err != nil {
		t.Fatalf("load last handoff: %v", err)
	}
	if state != domain.HandoffStateAbandoned {
		t.Fatalf("last handoff state = %q, want abandoned", state)
	}
	if !strings.Contains(reason, "without declaring a session") {
		t.Fatalf("last handoff reason = %q, want the missing-session failure", reason)
	}

	excluded, err := orchRepo.IsSessionAutoSuccessorExcluded(ctx, sessAID)
	if err != nil {
		t.Fatalf("IsSessionAutoSuccessorExcluded: %v", err)
	}
	if !excluded {
		t.Fatalf("expected 2 abandoned auto handoffs to suspend automatic handoffs")
	}
	var suspendedLines int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1
		  AND kind = 'system'
		  AND event = 'launch_failed'
		  AND event_data->>'abandoned_auto' IS NOT NULL
		  AND caused_by_session = $2
	`, threadID, sessAID).Scan(&suspendedLines); err != nil {
		t.Fatalf("count breaker suspension lines: %v", err)
	}
	if suspendedLines != 1 {
		t.Fatalf("breaker suspension lines = %d, want exactly 1 when the breaker trips", suspendedLines)
	}
}
