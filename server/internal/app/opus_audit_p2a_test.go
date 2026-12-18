package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type p2aFakeClock struct {
	now time.Time
}

func (c *p2aFakeClock) Now() time.Time { return c.now }

func (c *p2aFakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func TestHandoffForwardCursorsAndSpawnBriefDeliveryPostgres(t *testing.T) {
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

	// Create open thread 1 with two historical messages from agent B, plus a breadcrumb.
	var thread1ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'free', $3, $4, $5)
		RETURNING id
	`, "Handoff Thread "+suffix, userID, agentAID, sessAID, now).Scan(&thread1ID); err != nil {
		t.Fatalf("insert thread 1: %v", err)
	}
	var msg1ID, msg2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'historical message 1', $4)
		RETURNING id
	`, thread1ID, userID, agentBID, now).Scan(&msg1ID); err != nil {
		t.Fatalf("insert msg1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'historical message 2', $4)
		RETURNING id
	`, thread1ID, userID, agentBID, now.Add(time.Second)).Scan(&msg2ID); err != nil {
		t.Fatalf("insert msg2: %v", err)
	}
	var bc1ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, from_agent, created_at, received_at, received_mode)
		VALUES ($1, $2, $3, 'signal', 'historical breadcrumb', $4, $5, $5, 'push')
		RETURNING id
	`, agentAID, sessAID, thread1ID, agentBID, now).Scan(&bc1ID); err != nil {
		t.Fatalf("insert bc1: %v", err)
	}

	// Predecessor session A participated in thread 1 with reads_from=msg1ID and receipt up to msg2ID.
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, $5)
	`, thread1ID, agentAID, sessAID, now, msg1ID); err != nil {
		t.Fatalf("insert predecessor participant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, 'push')
	`, sessAID, thread1ID, msg2ID, now); err != nil {
		t.Fatalf("insert predecessor receipt: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE sessions SET inbox_msg_cursor = $2, inbox_bc_cursor = $3 WHERE id = $1
	`, sessAID, msg2ID, bc1ID); err != nil {
		t.Fatalf("set predecessor cursors: %v", err)
	}

	// Create successor session via SessionRepo.CreateSession and verify initial cursors are initialized to max(id).
	succSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "s" + suffix[:4],
		SessionKey: "sk-succ-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession successor: %v", err)
	}
	var initMsgCur, initBCCur int64
	if err := pool.QueryRow(ctx, `
		SELECT inbox_msg_cursor, inbox_bc_cursor FROM sessions WHERE id = $1
	`, succSess.ID).Scan(&initMsgCur, &initBCCur); err != nil {
		t.Fatalf("read initial cursors: %v", err)
	}
	if initMsgCur < msg2ID || initBCCur < bc1ID {
		t.Fatalf("initial cursors = (%d, %d), want >= (%d, %d)", initMsgCur, initBCCur, msg2ID, bc1ID)
	}

	// Create a handoff in 'launch' state and complete handoff attachment.
	due := now.Add(10 * time.Minute)
	h, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessAID,
		AgentID:         agentAID,
		State:           domain.HandoffStateLaunch,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		HandoffNote:     "carry on",
		RequestedAt:     now,
		DueAt:           &due,
		TriggerKind:     "manual",
	})
	if err != nil {
		t.Fatalf("CreateHandoff: %v", err)
	}

	// Force successor cursor lower than predecessor to prove CompleteHandoffAttachment forwards GREATEST.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET inbox_msg_cursor = 0, inbox_bc_cursor = 0 WHERE id = $1`, succSess.ID); err != nil {
		t.Fatalf("reset successor cursors: %v", err)
	}

	done, transferred, err := orchRepo.CompleteHandoffAttachment(ctx, h.ID, sessAID, agentAID, succSess.ID, "handoff relay line", nil, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("CompleteHandoffAttachment: %v", err)
	}
	if !done || len(transferred) != 1 || transferred[0].ThreadID != thread1ID {
		t.Fatalf("unexpected handoff attachment result: done=%v transferred=%+v", done, transferred)
	}

	// Verify reads_from matches predecessor's reads_from (reading floor), while
	// thread_receipts and inbox cursors prevent historical push replay.
	var succReadsFrom int64
	if err := pool.QueryRow(ctx, `
		SELECT reads_from FROM thread_participants WHERE thread_id = $1 AND session_id = $2
	`, thread1ID, succSess.ID).Scan(&succReadsFrom); err != nil {
		t.Fatalf("read successor reads_from: %v", err)
	}
	if succReadsFrom != msg1ID {
		t.Fatalf("successor reads_from = %d, want predecessor reads_from %d", succReadsFrom, msg1ID)
	}
	var succReceiptUpto int64
	if err := pool.QueryRow(ctx, `
		SELECT received_upto FROM thread_receipts WHERE thread_id = $1 AND session_id = $2
	`, thread1ID, succSess.ID).Scan(&succReceiptUpto); err != nil {
		t.Fatalf("read successor thread_receipt: %v", err)
	}
	if succReceiptUpto != msg2ID {
		t.Fatalf("successor received_upto = %d, want %d", succReceiptUpto, msg2ID)
	}
	var succMsgCur, succBCCur int64
	if err := pool.QueryRow(ctx, `
		SELECT inbox_msg_cursor, inbox_bc_cursor FROM sessions WHERE id = $1
	`, succSess.ID).Scan(&succMsgCur, &succBCCur); err != nil {
		t.Fatalf("read successor cursors: %v", err)
	}
	if succMsgCur < msg2ID || succBCCur < bc1ID {
		t.Fatalf("successor cursors = (%d, %d), want >= (%d, %d)", succMsgCur, succBCCur, msg2ID, bc1ID)
	}

	// Historical messages msg1ID and msg2ID must NOT be replayed to successor.
	items, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: succSess.ID,
		AgentID:   agentAID,
		MachineID: machineID,
		WakeMode:  "push",
	}, succMsgCur, succBCCur, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems for successor: %v", err)
	}
	for _, it := range items {
		if it.Kind == "message" && (it.MessageID == msg1ID || it.MessageID == msg2ID) {
			t.Fatalf("historical message %d was replayed to successor after handoff", it.MessageID)
		}
	}

	// Freshly spawned session with brief_message_id posted BEFORE CreateSession must still receive its brief.
	var thread2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'invitation', $3, $4, $5)
		RETURNING id
	`, "Spawn Brief Thread "+suffix, userID, agentAID, sessAID, now).Scan(&thread2ID); err != nil {
		t.Fatalf("insert thread 2: %v", err)
	}
	var oldBriefThreadMsgID, briefMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'older discussion before spawn', $4)
		RETURNING id
	`, thread2ID, userID, agentBID, now).Scan(&oldBriefThreadMsgID); err != nil {
		t.Fatalf("insert old message: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'spawn brief for new session', $4)
		RETURNING id
	`, thread2ID, userID, agentBID, now.Add(time.Second)).Scan(&briefMsgID); err != nil {
		t.Fatalf("insert brief message: %v", err)
	}

	spawnedSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "p" + suffix[:4],
		SessionKey: "sk-spawned-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession spawned: %v", err)
	}
	joined, _, err := orchRepo.AutoJoinSpawnedSession(ctx, thread2ID, agentAID, spawnedSess.ID, &agentBID, briefMsgID, "joined", nil, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("AutoJoinSpawnedSession: %v", err)
	}
	if !joined {
		t.Fatalf("expected spawned session to join thread 2")
	}

	var spawnedCur int64
	if err := pool.QueryRow(ctx, `SELECT inbox_msg_cursor FROM sessions WHERE id = $1`, spawnedSess.ID).Scan(&spawnedCur); err != nil {
		t.Fatalf("read spawned cursor: %v", err)
	}
	if spawnedCur != briefMsgID-1 {
		t.Fatalf("spawned inbox_msg_cursor = %d, want %d", spawnedCur, briefMsgID-1)
	}
	spawnItems, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: spawnedSess.ID,
		AgentID:   agentAID,
		MachineID: machineID,
		WakeMode:  "push",
	}, spawnedCur, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems for spawned session: %v", err)
	}
	var sawBrief, sawOld bool
	for _, it := range spawnItems {
		if it.Kind == "message" {
			if it.MessageID == briefMsgID {
				sawBrief = true
			}
			if it.MessageID == oldBriefThreadMsgID || it.MessageID == msg1ID || it.MessageID == msg2ID {
				sawOld = true
			}
		}
	}
	if !sawBrief {
		t.Fatalf("expected spawned session to receive brief message %d, got %+v", briefMsgID, spawnItems)
	}
	if sawOld {
		t.Fatalf("did not expect spawned session to receive older messages, got %+v", spawnItems)
	}

	// JoinThread on an existing thread keeps reads_from = 0 for full history
	// reading while seeding thread_receipts to max(id) to prevent push replay.
	msgSvc := NewMessagingService(txMgr, msgRepo, nil, nil, clk)
	joinerSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentBID,
		Code:       "j" + suffix[:4],
		SessionKey: "sk-join-" + suffix,
		Adapter:    "codex",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession joiner: %v", err)
	}
	joinActor := domain.Actor{
		Kind:      domain.ActorSession,
		UserID:    userID,
		MachineID: machineID,
		AgentID:   agentBID,
		SessionID: joinerSess.ID,
	}
	joinRes, err := msgSvc.JoinThread(ctx, joinActor, thread1ID, "joining to read the thread")
	if err != nil {
		t.Fatalf("JoinThread: %v", err)
	}
	var maxThread1MsgID int64
	if err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM messages WHERE thread_id = $1`, thread1ID).Scan(&maxThread1MsgID); err != nil {
		t.Fatalf("max msg id in thread 1: %v", err)
	}
	if joinRes.Participant.ReadsFrom != 0 {
		t.Fatalf("JoinThread reads_from = %d, want 0", joinRes.Participant.ReadsFrom)
	}
	var joinerReceiptUpto int64
	if err := pool.QueryRow(ctx, `
		SELECT received_upto FROM thread_receipts WHERE thread_id = $1 AND session_id = $2
	`, thread1ID, joinerSess.ID).Scan(&joinerReceiptUpto); err != nil {
		t.Fatalf("read joiner thread_receipt: %v", err)
	}
	if joinerReceiptUpto != maxThread1MsgID {
		t.Fatalf("JoinThread received_upto = %d, want %d", joinerReceiptUpto, maxThread1MsgID)
	}
	joinItems, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: joinerSess.ID,
		AgentID:   agentBID,
		MachineID: machineID,
		WakeMode:  "push",
	}, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems for joiner: %v", err)
	}
	for _, it := range joinItems {
		if it.Kind == "message" && it.ThreadID == thread1ID {
			t.Fatalf("historical message %d from thread %d was replayed to joiner", it.MessageID, thread1ID)
		}
	}
}

func TestSpawnActionLookupAndPendingHandoffEndsPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessPredID, _, sessSuccID := seedO4UserAndAgents(t, ctx, pool, suffix)
	workerRepo := postgres.NewWorkerRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)

	// Insert a handoff spawn action with target_session_id = predecessor, but result.session_id = successor.
	var crossActionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_handle,
			depth, state, parameters, result, requested_at
		)
		VALUES (
			'agora/host.session.spawn', $1, 'human', 'owner',
			1, 'done', $2::jsonb, $3::jsonb, $4
		)
		RETURNING id
	`, sessPredID,
		fmt.Sprintf(`{"machine_id": %d}`, machineID),
		fmt.Sprintf(`{"session_id": %d}`, sessSuccID),
		now,
	).Scan(&crossActionID); err != nil {
		t.Fatalf("insert cross-wired spawn action: %v", err)
	}

	// Predecessor must NOT match an action whose result.session_id names a different session.
	if act, err := workerRepo.FindSpawnActionForSession(ctx, sessPredID, machineID, "sk-a-"+suffix); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("WorkerRepo.FindSpawnActionForSession(pred) = (%d, %v), want ErrNotFound", act.ID, err)
	}
	if act, err := orchRepo.FindSpawnActionForSession(ctx, sessPredID, machineID, "sk-a-"+suffix); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("OrchestrationRepo.FindSpawnActionForSession(pred) = (%d, %v), want ErrNotFound", act.ID, err)
	}

	// Successor MUST match the action via result.session_id.
	foundSucc, err := workerRepo.FindSpawnActionForSession(ctx, sessSuccID, machineID, "sk-b-"+suffix)
	if err != nil || foundSucc.ID != crossActionID {
		t.Fatalf("WorkerRepo.FindSpawnActionForSession(succ) = (%d, %v), want %d", foundSucc.ID, err, crossActionID)
	}

	// Python-migrated spawn action with target_session_id IS NULL matched by result.session_id and by parameters.session_key.
	var sessMigr1ID, sessMigr2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
		VALUES ($1, $2, 'worker', $3, 'claude', 'push', 2001, '/tmp')
		RETURNING id
	`, agentAID, "m1"+suffix[:3], "sk-m1-"+suffix).Scan(&sessMigr1ID); err != nil {
		t.Fatalf("insert migrated session 1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
		VALUES ($1, $2, 'worker', $3, 'claude', 'push', 2002, '/tmp')
		RETURNING id
	`, agentAID, "m2"+suffix[:3], "sk-m2-"+suffix).Scan(&sessMigr2ID); err != nil {
		t.Fatalf("insert migrated session 2: %v", err)
	}
	var migrAct1ID, migrAct2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_handle,
			depth, state, parameters, result, requested_at
		)
		VALUES ('launch', NULL, 'human', 'owner', 1, 'done', $1::jsonb, $2::jsonb, $3)
		RETURNING id
	`, fmt.Sprintf(`{"machine_id": %d}`, machineID), fmt.Sprintf(`{"session_id": %d}`, sessMigr1ID), now).Scan(&migrAct1ID); err != nil {
		t.Fatalf("insert migrated action 1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_handle,
			depth, state, parameters, result, requested_at
		)
		VALUES ('agora/host.session.spawn', NULL, 'human', 'owner', 1, 'done', $1::jsonb, '{}'::jsonb, $2)
		RETURNING id
	`, fmt.Sprintf(`{"machine_id": %d, "session_key": "sk-m2-%s"}`, machineID, suffix), now).Scan(&migrAct2ID); err != nil {
		t.Fatalf("insert migrated action 2: %v", err)
	}

	got1, err := workerRepo.FindSpawnActionForSession(ctx, sessMigr1ID, machineID, "sk-m1-"+suffix)
	if err != nil || got1.ID != migrAct1ID {
		t.Fatalf("FindSpawnActionForSession(migr1) = (%d, %v), want %d", got1.ID, err, migrAct1ID)
	}
	got2, err := workerRepo.FindSpawnActionForSession(ctx, sessMigr2ID, machineID, "sk-m2-"+suffix)
	if err != nil || got2.ID != migrAct2ID {
		t.Fatalf("FindSpawnActionForSession(migr2) = (%d, %v), want %d", got2.ID, err, migrAct2ID)
	}

	// Verify ListPendingHandoffEnds reports launched_by_agora accurately for all three cases.
	for _, sid := range []int64{sessPredID, sessMigr1ID, sessMigr2ID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, handoff_note, successor_session_id,
				requested_at, done_at, wait_ends_at, trigger_kind
			)
			VALUES ($1, $2, 'done', 'human', 'owner', $3, 'note', $4, $5, $5, $5, 'manual')
		`, sid, agentAID, userID, sessSuccID, now); err != nil {
			t.Fatalf("insert done handoff for session %d: %v", sid, err)
		}
	}

	pendingEnds, err := workerRepo.ListPendingHandoffEnds(ctx)
	if err != nil {
		t.Fatalf("ListPendingHandoffEnds: %v", err)
	}
	bySession := make(map[int64]bool, len(pendingEnds))
	for _, pe := range pendingEnds {
		bySession[pe.SessionID] = pe.LaunchedByAgora
	}
	if bySession[sessPredID] {
		t.Fatalf("expected LaunchedByAgora=false for predecessor with cross-wired spawn action")
	}
	if !bySession[sessMigr1ID] {
		t.Fatalf("expected LaunchedByAgora=true for migrated session 1 (target_session_id IS NULL, result.session_id match)")
	}
	if !bySession[sessMigr2ID] {
		t.Fatalf("expected LaunchedByAgora=true for migrated session 2 (target_session_id IS NULL, parameters.session_key match)")
	}
}

func TestAutoHandoffGuardsPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessManualID, _, sessLaunched1ID := seedO4UserAndAgents(t, ctx, pool, suffix)
	if _, err := pool.Exec(ctx, `
		UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 200000 WHERE id = $1
	`, userID); err != nil {
		t.Fatalf("enable auto_successor: %v", err)
	}

	// Create a second Odea-launched session on the same machine.
	var sessLaunched2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
		VALUES ($1, $2, 'dev2', $3, 'claude', 'push', 3001, '/tmp')
		RETURNING id
	`, agentAID, "l2"+suffix[:3], "sk-l2-"+suffix).Scan(&sessLaunched2ID); err != nil {
		t.Fatalf("insert launched session 2: %v", err)
	}

	// Seed spawn actions ONLY for sessLaunched1ID and sessLaunched2ID (NOT for sessManualID).
	for _, sid := range []int64{sessLaunched1ID, sessLaunched2ID} {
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
	eph := postgres.NewEphemeralStore(pool, clk)
	orchSvc.SetEphemeralStore(eph)

	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "mach-" + suffix,
	}
	highCtx := 250000
	maxCtx := 300000

	// 1. Non-Odea-launched session must NOT trigger auto-handoff.
	acksManual, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessManualID, ContextUsed: &highCtx, ContextMax: &maxCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics manual: %v", err)
	}
	if len(acksManual) != 1 || acksManual[0].AutoHandoffTriggered {
		t.Fatalf("expected non-Odea-launched session not to trigger auto-handoff, got %+v", acksManual)
	}

	// 2. First Odea-launched session triggers auto-handoff.
	acks1, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessLaunched1ID, ContextUsed: &highCtx, ContextMax: &maxCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics launched1: %v", err)
	}
	if len(acks1) != 1 || !acks1[0].AutoHandoffTriggered {
		t.Fatalf("expected first Odea-launched session to trigger auto-handoff, got %+v", acks1)
	}

	// 3. Global 1-minute rate limit blocks second Odea-launched session 10s later.
	clk.Advance(10 * time.Second)
	acks2Blocked, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessLaunched2ID, ContextUsed: &highCtx, ContextMax: &maxCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics launched2 blocked: %v", err)
	}
	if len(acks2Blocked) != 1 || acks2Blocked[0].AutoHandoffTriggered {
		t.Fatalf("expected global 1/min rate limit to block second session, got %+v", acks2Blocked)
	}

	// After 65s (> 1 min), second session is allowed to trigger.
	clk.Advance(65 * time.Second)
	acks2Allowed, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessLaunched2ID, ContextUsed: &highCtx, ContextMax: &maxCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics launched2 allowed: %v", err)
	}
	if len(acks2Allowed) != 1 || !acks2Allowed[0].AutoHandoffTriggered {
		t.Fatalf("expected second session to trigger after 1 min global interval, got %+v", acks2Allowed)
	}

	// 4. Abandoning 2 handoffs on sessLaunched1ID leaves the guard counting them.
	var firstHandoffID int64
	if err := pool.QueryRow(ctx, `
		SELECT id FROM handoffs WHERE session_id = $1 AND state IN ('handoff_note', 'launch') ORDER BY id DESC LIMIT 1
	`, sessLaunched1ID).Scan(&firstHandoffID); err != nil {
		t.Fatalf("lookup first handoff: %v", err)
	}
	if ok, err := workerRepo.AbandonHandoff(ctx, firstHandoffID, "expired 1", clk.Now()); err != nil || !ok {
		t.Fatalf("AbandonHandoff #1: ok=%v err=%v", ok, err)
	}
	// Create and abandon a 2nd handoff on sessLaunched1ID.
	due2 := clk.Now().Add(5 * time.Minute)
	h2, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessLaunched1ID,
		AgentID:         agentAID,
		State:           domain.HandoffStateNote,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		RequestedAt:     clk.Now(),
		DueAt:           &due2,
		TriggerKind:     "auto",
	})
	if err != nil {
		t.Fatalf("CreateHandoff #2: %v", err)
	}
	if ok, err := workerRepo.AbandonHandoff(ctx, h2.ID, "expired 2", clk.Now()); err != nil || !ok {
		t.Fatalf("AbandonHandoff #2: ok=%v err=%v", ok, err)
	}
	guard, err := orchRepo.GetSessionAutoHandoffGuard(ctx, sessLaunched1ID)
	if err != nil {
		t.Fatalf("GetSessionAutoHandoffGuard: %v", err)
	}
	if guard.AbandonedCount != 2 {
		t.Fatalf("guard.AbandonedCount = %d after 2 abandoned auto handoffs, want 2", guard.AbandonedCount)
	}

	// 5. Refusal cooldown: record a refusal and verify cooldown blocks immediate retry.
	clk.Advance(2 * time.Hour)
	orchSvc.recordAutoHandoffRefusal(ctx, sessLaunched2ID, clk.Now())
	if !orchSvc.isAutoHandoffRefusalOnCooldown(ctx, sessLaunched2ID, clk.Now().Add(5*time.Minute)) {
		t.Fatalf("expected refusal cooldown to remain active after 5 minutes")
	}
	if orchSvc.isAutoHandoffRefusalOnCooldown(ctx, sessLaunched2ID, clk.Now().Add(16*time.Minute)) {
		t.Fatalf("expected refusal cooldown to expire after 16 minutes")
	}
}

func TestDeliverySnapshotHorizonPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)
	orchRepo := postgres.NewOrchestrationRepo(pool)

	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'invitation', $3, $4, $5)
		RETURNING id
	`, "Snapshot Horizon "+suffix, userID, agentAID, sessAID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
		VALUES ($1, $2, $3, 'member', 0)
	`, threadID, agentBID, sessBID); err != nil {
		t.Fatalf("add participant: %v", err)
	}

	// Start txOpen and insert msgEarly (lower ID) WITHOUT committing yet.
	txOpen, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txOpen: %v", err)
	}
	defer func() { _ = txOpen.Rollback(ctx) }()

	var msgEarlyID int64
	if err := txOpen.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'early uncommitted message', $5)
		RETURNING id
	`, threadID, userID, agentAID, sessAID, now).Scan(&msgEarlyID); err != nil {
		t.Fatalf("insert msgEarly in txOpen: %v", err)
	}

	// Commit msgLate (higher ID) on another connection while txOpen is still open.
	var msgLateID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'late committed message', $5)
		RETURNING id
	`, threadID, userID, agentAID, sessAID, now.Add(time.Millisecond)).Scan(&msgLateID); err != nil {
		t.Fatalf("insert msgLate: %v", err)
	}
	if msgEarlyID >= msgLateID {
		t.Fatalf("expected msgEarlyID (%d) < msgLateID (%d)", msgEarlyID, msgLateID)
	}

	st := domain.DeliverySessionState{
		SessionID: sessBID,
		AgentID:   agentBID,
		MachineID: machineID,
		WakeMode:  "push",
	}

	// While txOpen is still open, FetchUndeliveredItems must NOT return msgLate (its xmin >= snapshot xmin).
	itemsWhileOpen, err := orchRepo.FetchUndeliveredItems(ctx, st, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems while txOpen active: %v", err)
	}
	for _, it := range itemsWhileOpen {
		if it.Kind == "message" && it.MessageID == msgLateID {
			t.Fatalf("msgLate (%d) was returned while earlier txOpen (msgEarly %d) was still uncommitted", msgLateID, msgEarlyID)
		}
	}

	// Commit txOpen; now BOTH msgEarly and msgLate are below the snapshot horizon and delivered in ID order.
	if err := txOpen.Commit(ctx); err != nil {
		t.Fatalf("commit txOpen: %v", err)
	}

	itemsAfterCommit, err := orchRepo.FetchUndeliveredItems(ctx, st, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems after commit: %v", err)
	}
	var gotEarly, gotLate bool
	for _, it := range itemsAfterCommit {
		if it.Kind == "message" {
			if it.MessageID == msgEarlyID {
				gotEarly = true
			}
			if it.MessageID == msgLateID {
				gotLate = true
			}
		}
	}
	if !gotEarly || !gotLate {
		t.Fatalf("expected both msgEarly (%d) and msgLate (%d) after commit, got %+v", msgEarlyID, msgLateID, itemsAfterCommit)
	}

	// Acknowledge up to msgLateID; subsequent fetch must return 0 items.
	if _, _, err := orchRepo.AdvanceDeliveryCursor(ctx, sessBID, msgLateID, 0, "push", now.Add(time.Second)); err != nil {
		t.Fatalf("AdvanceDeliveryCursor: %v", err)
	}
	itemsFinal, err := orchRepo.FetchUndeliveredItems(ctx, st, msgLateID, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems final: %v", err)
	}
	if len(itemsFinal) != 0 {
		t.Fatalf("expected 0 items after ack, got %+v", itemsFinal)
	}
	_ = ports.RealClock{}
}
