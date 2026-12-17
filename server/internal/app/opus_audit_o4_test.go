package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func seedO4UserAndAgents(t *testing.T, ctx context.Context, pool *pgxpool.Pool, suffix string) (
	userID, machineID, humanAgentID, agentAID, sessAID, agentBID, sessBID int64,
) {
	t.Helper()
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ($1, $2, $3)
		RETURNING id
	`, "o4-"+suffix, "User "+suffix, "o4-"+suffix+"@example.test").Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind)
		VALUES ($1, $2, 'machine')
		RETURNING id
	`, userID, "mach-"+suffix).Scan(&machineID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id)
		VALUES ($1, $2, 'human', 'agora', $3)
		RETURNING id
	`, "human-"+suffix, machineID, userID).Scan(&humanAgentID); err != nil {
		t.Fatalf("insert human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo)
		VALUES ($1, $2, 'claude', 'repo')
		RETURNING id
	`, "agent-a-"+suffix, machineID).Scan(&agentAID); err != nil {
		t.Fatalf("insert agent A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
		VALUES ($1, $2, 'dev', $3, 'claude', 'push', 1001, '/tmp')
		RETURNING id
	`, agentAID, "a"+suffix[:4], "sk-a-"+suffix).Scan(&sessAID); err != nil {
		t.Fatalf("insert session A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo)
		VALUES ($1, $2, 'codex', 'repo')
		RETURNING id
	`, "agent-b-"+suffix, machineID).Scan(&agentBID); err != nil {
		t.Fatalf("insert agent B: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
		VALUES ($1, $2, 'reviewer', $3, 'codex', 'push', 1002, '/tmp')
		RETURNING id
	`, agentBID, "b"+suffix[:4], "sk-b-"+suffix).Scan(&sessBID); err != nil {
		t.Fatalf("insert session B: %v", err)
	}
	return userID, machineID, humanAgentID, agentAID, sessAID, agentBID, sessBID
}

func TestDefaultWorkerConfigFreshnessThresholds(t *testing.T) {
	cfg := DefaultWorkerConfig()
	if cfg.ColdCloseAfter != 72*time.Hour {
		t.Fatalf("ColdCloseAfter = %v, want 72h", cfg.ColdCloseAfter)
	}
	if cfg.ArchiveAfter != 240*time.Hour {
		t.Fatalf("ArchiveAfter = %v, want 240h", cfg.ArchiveAfter)
	}
}

func TestFetchUndeliveredItemsOutOfOrderCommitSafety(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)

	var thread1ID, thread2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'invitation', $3, $4, $5)
		RETURNING id
	`, "Thread 1 "+suffix, userID, agentAID, sessAID, now).Scan(&thread1ID); err != nil {
		t.Fatalf("insert thread 1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'invitation', $3, $4, $5)
		RETURNING id
	`, "Thread 2 "+suffix, userID, agentAID, sessAID, now).Scan(&thread2ID); err != nil {
		t.Fatalf("insert thread 2: %v", err)
	}
	for _, tid := range []int64{thread1ID, thread2ID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
			VALUES ($1, $2, $3, 'member', 0)
		`, tid, agentBID, sessBID); err != nil {
			t.Fatalf("add participant to thread %d: %v", tid, err)
		}
	}

	// Insert msgA (lower ID) in thread 1 and msgB (higher ID) in thread 2.
	var msgAID, msgBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'late-commit message', $5)
		RETURNING id
	`, thread1ID, userID, agentAID, sessAID, now).Scan(&msgAID); err != nil {
		t.Fatalf("insert msgA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'early-commit message', $5)
		RETURNING id
	`, thread2ID, userID, agentAID, sessAID, now.Add(time.Millisecond)).Scan(&msgBID); err != nil {
		t.Fatalf("insert msgB: %v", err)
	}
	if msgAID >= msgBID {
		t.Fatalf("expected msgAID (%d) < msgBID (%d)", msgAID, msgBID)
	}

	// Message A holds two files, one of them archived.
	var fileID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO attachments (thread_id, name, content_type, size_bytes, sha256, object_key, created_by, created_at)
		VALUES ($1, 'plan.txt', 'text/plain', 4, repeat('a', 64), $2, $3, $4)
		RETURNING id
	`, thread1ID, "files/plan-"+suffix, agentAID, now).Scan(&fileID); err != nil {
		t.Fatalf("insert file: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		WITH old AS (
			INSERT INTO attachments (thread_id, name, content_type, size_bytes, sha256, object_key, created_by, created_at, archived_at)
			VALUES ($1, 'old.txt', 'text/plain', 4, repeat('b', 64), $2, $3, $4, $4)
			RETURNING id
		)
		INSERT INTO message_files (message_id, attachment_id, position)
		SELECT $5::bigint, id, 1 FROM old UNION ALL SELECT $5::bigint, $6::bigint, 2
	`, thread1ID, "files/old-"+suffix, agentAID, now, msgAID, fileID); err != nil {
		t.Fatalf("link files: %v", err)
	}

	// Insert two breadcrumbs so bcA < bcB; mark bcB received and leave bcA unreceived.
	var bcAID, bcBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, from_agent, created_at)
		VALUES ($1, $2, $3, 'signal', 'late breadcrumb', $4, $5)
		RETURNING id
	`, agentBID, sessBID, thread1ID, agentAID, now).Scan(&bcAID); err != nil {
		t.Fatalf("insert bcA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, from_agent, created_at, received_at, received_mode)
		VALUES ($1, $2, $3, 'signal', 'early breadcrumb', $4, $5, $5, 'push')
		RETURNING id
	`, agentBID, sessBID, thread2ID, agentAID, now).Scan(&bcBID); err != nil {
		t.Fatalf("insert bcB: %v", err)
	}

	// Simulate that session B already received and acked msgB (and bcB) while msgA/bcA
	// were still uncommitted: session cursors are at (msgBID, bcBID), thread 2 has
	// receipt up to msgBID, and thread 1 has no receipt yet.
	if _, err := pool.Exec(ctx, `
		UPDATE sessions SET inbox_msg_cursor = $2, inbox_bc_cursor = $3 WHERE id = $1
	`, sessBID, msgBID, bcBID); err != nil {
		t.Fatalf("set session cursors: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, 'push')
	`, sessBID, thread2ID, msgBID, now); err != nil {
		t.Fatalf("insert thread 2 receipt: %v", err)
	}

	repo := postgres.NewOrchestrationRepo(pool)
	st := domain.DeliverySessionState{
		SessionID: sessBID,
		AgentID:   agentBID,
		MachineID: machineID,
		WakeMode:  "push",
	}

	// Fetch with cursors already at (msgBID, bcBID): must still return msgA and bcA,
	// and must not re-deliver msgB or bcB.
	items, err := repo.FetchUndeliveredItems(ctx, st, msgBID, bcBID, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems first call: %v", err)
	}
	var gotMsgA, gotMsgB, gotBCA, gotBCB bool
	for _, it := range items {
		switch it.Kind {
		case "message":
			if it.MessageID == msgAID {
				gotMsgA = true
				if len(it.Files) != 1 || it.Files[0].ID != fileID || it.Files[0].Name != "plan.txt" {
					t.Errorf("files of message A: %+v", it.Files)
				}
			}
			if it.MessageID == msgBID {
				gotMsgB = true
			}
		case "breadcrumb":
			if it.BreadcrumbID == bcAID {
				gotBCA = true
			}
			if it.BreadcrumbID == bcBID {
				gotBCB = true
			}
		}
	}
	if !gotMsgA {
		t.Fatalf("expected late-commit msgA (%d) to be returned, got items: %+v", msgAID, items)
	}
	if gotMsgB {
		t.Fatalf("did not expect already-acked msgB (%d) to be re-delivered", msgBID)
	}
	if !gotBCA {
		t.Fatalf("expected late-commit bcA (%d) to be returned, got items: %+v", bcAID, items)
	}
	if gotBCB {
		t.Fatalf("did not expect already-acked bcB (%d) to be re-delivered", bcBID)
	}

	// Ack at the same cursor (msgBID, bcBID): thread 1 receipt and bcA received_at are recorded.
	newMsg, newBC, err := repo.AdvanceDeliveryCursor(ctx, sessBID, msgBID, bcBID, "push", now.Add(time.Second))
	if err != nil {
		t.Fatalf("AdvanceDeliveryCursor: %v", err)
	}
	if newMsg != msgBID || newBC != bcBID {
		t.Fatalf("cursor = (%d, %d), want (%d, %d)", newMsg, newBC, msgBID, bcBID)
	}

	// Second fetch: neither msgA nor bcA may be returned again.
	items2, err := repo.FetchUndeliveredItems(ctx, st, msgBID, bcBID, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems second call: %v", err)
	}
	if len(items2) != 0 {
		t.Fatalf("expected 0 items after ack, got %d: %+v", len(items2), items2)
	}
}

func TestNonParticipantSessionCannotReadThreadOrLeaveReceipt(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)

	repo := postgres.NewMessagingRepo(pool)
	authRepo := postgres.NewAuthRepo(pool)
	tx := postgres.NewTxManager(pool)
	svc := NewMessagingService(tx, repo, authRepo, &auditBus{}, &auditClock{now: now})

	actorA := domain.Actor{
		Kind:      domain.ActorSession,
		UserID:    userID,
		MachineID: machineID,
		AgentID:   agentAID,
		SessionID: sessAID,
	}
	actorB := domain.Actor{
		Kind:      domain.ActorSession,
		UserID:    userID,
		MachineID: machineID,
		AgentID:   agentBID,
		SessionID: sessBID,
	}

	for _, access := range []string{domain.ThreadAccessInvitation, domain.ThreadAccessFree} {
		th, err := svc.CreateThread(ctx, actorA, CreateThreadInput{
			Subject:      "Scoped thread " + access + " " + suffix,
			Access:       access,
			Participants: []string{"human-" + suffix + "@agora"},
		})
		if err != nil {
			t.Fatalf("CreateThread (%s): %v", access, err)
		}
		if _, err := svc.PostMessage(ctx, actorA, PostMessageInput{
			ThreadID: th.ID,
			Content:  "hello from creator",
		}); err != nil {
			t.Fatalf("PostMessage (%s): %v", access, err)
		}

		// Non-participant session B must get 403 not_participant on GetThread and ListMessages.
		_, err = svc.GetThread(ctx, actorB, th.ID)
		assertForbiddenNotParticipant(t, "GetThread/"+access, err)

		_, err = svc.ListMessages(ctx, actorB, ListMessagesInput{ThreadID: th.ID, Limit: 20})
		assertForbiddenNotParticipant(t, "ListMessages/"+access, err)

		// Verify zero receipts were left for session B.
		var receiptCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM thread_receipts WHERE session_id = $1 AND thread_id = $2
		`, sessBID, th.ID).Scan(&receiptCount); err != nil {
			t.Fatalf("count receipts: %v", err)
		}
		if receiptCount != 0 {
			t.Fatalf("expected 0 receipts for non-participant session on %s thread, got %d", access, receiptCount)
		}

		// On a free thread, session B can explicitly join and then read normally.
		if access == domain.ThreadAccessFree {
			if _, err := svc.JoinThread(ctx, actorB, th.ID, "auditing the free thread"); err != nil {
				t.Fatalf("JoinThread on free thread: %v", err)
			}
			page, err := svc.ListMessages(ctx, actorB, ListMessagesInput{ThreadID: th.ID, Limit: 20})
			if err != nil {
				t.Fatalf("ListMessages after JoinThread: %v", err)
			}
			if len(page.Items) == 0 {
				t.Fatalf("expected messages after joining free thread")
			}
		} else {
			_, err := svc.JoinThread(ctx, actorB, th.ID, "auditing the invitation thread")
			assertForbiddenNotParticipant(t, "JoinThread/invitation", err)
		}
	}
}

func assertForbiddenNotParticipant(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected 403 not_participant error, got nil", label)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("%s: expected *domain.Refusal, got %T: %v", label, err, err)
	}
	if ref.Status != http.StatusForbidden {
		t.Fatalf("%s: status = %d, want %d", label, ref.Status, http.StatusForbidden)
	}
	if ref.Code != apiv3.CodeNotParticipant {
		t.Fatalf("%s: code = %q, want %q", label, ref.Code, apiv3.CodeNotParticipant)
	}
}

func TestColdCloseExemptionsAndClosedThreadSystemMessageGuard(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)
	staleAt := now.Add(-80 * time.Hour) // older than 72h cold-close threshold

	userID, _, humanAgentID, agentAID, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)

	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name)
		VALUES ($1)
		RETURNING id
	`, "Org "+suffix).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name)
		VALUES ($1, $2)
		RETURNING id
	`, orgID, "Team "+suffix).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}

	createStaleThread := func(label string) int64 {
		var tid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, created_at, last_activity_at)
			VALUES ($1, $2, 'personal', 'invitation', $3, $4, $5, $5)
			RETURNING id
		`, label+" "+suffix, userID, agentAID, sessAID, staleAt).Scan(&tid); err != nil {
			t.Fatalf("insert stale thread %s: %v", label, err)
		}
		return tid
	}

	thPlain := createStaleThread("plain")
	thHumanReq := createStaleThread("human-req")
	thAnnouncement := createStaleThread("announcement")
	thWakeup := createStaleThread("wakeup")

	// 1. Open human question on thHumanReq.
	var reqMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'request', $3, $4, 'Need human decision', $5)
		RETURNING id
	`, thHumanReq, userID, agentAID, sessAID, staleAt).Scan(&reqMsgID); err != nil {
		t.Fatalf("insert human request message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO request_statuses (message_id, agent_id)
		VALUES ($1, $2)
	`, reqMsgID, humanAgentID); err != nil {
		t.Fatalf("insert human request status: %v", err)
	}

	// 2. Active unclaimed announcement on thAnnouncement.
	var annMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'Open team announcement', $5)
		RETURNING id
	`, thAnnouncement, userID, agentAID, sessAID, staleAt).Scan(&annMsgID); err != nil {
		t.Fatalf("insert announcement message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO announcements (message_id, team_id, created_at)
		VALUES ($1, $2, $3)
	`, annMsgID, teamID, staleAt); err != nil {
		t.Fatalf("insert announcement: %v", err)
	}

	// 3. Active wakeup on thWakeup.
	if _, err := pool.Exec(ctx, `
		INSERT INTO wakeups (thread_id, number, body, first_fire_at, ends_at, next_fire_at, set_by_agent, set_by_session, state)
		VALUES ($1, 1, 'Check status', $2, $3, $2, $4, $5, 'active')
	`, thWakeup, now.Add(time.Hour), now.Add(24*time.Hour), agentAID, sessAID); err != nil {
		t.Fatalf("insert wakeup: %v", err)
	}

	workerRepo := postgres.NewWorkerRepo(pool)
	tx := postgres.NewTxManager(pool)
	ws := NewWorkerService(tx, workerRepo, &auditBus{}, nil, &auditClock{now: now}, nil, DefaultWorkerConfig())

	closedCount, _, err := ws.sweepThreadFreshness(ctx, now)
	if err != nil {
		t.Fatalf("sweepThreadFreshness: %v", err)
	}
	if closedCount < 1 {
		t.Fatalf("expected at least 1 thread closed, got %d", closedCount)
	}

	assertState := func(tid int64, want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, tid).Scan(&got); err != nil {
			t.Fatalf("query thread %d state: %v", tid, err)
		}
		if got != want {
			t.Fatalf("thread %d state = %q, want %q", tid, got, want)
		}
	}

	assertState(thPlain, domain.ThreadStateClosed)
	assertState(thHumanReq, domain.ThreadStateOpen)
	assertState(thAnnouncement, domain.ThreadStateOpen)
	assertState(thWakeup, domain.ThreadStateOpen)

	// Verify closed_cold system message was inserted on thPlain.
	var coldMsgCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND event = 'closed_cold'
	`, thPlain).Scan(&coldMsgCount); err != nil {
		t.Fatalf("count closed_cold messages: %v", err)
	}
	if coldMsgCount != 1 {
		t.Fatalf("expected 1 closed_cold system message on plain thread, got %d", coldMsgCount)
	}

	// Verify closed-thread guard: non-cold-close system lines must not be inserted into a closed thread.
	for _, ev := range []string{"end_warned", "end_requested", "wake"} {
		msgID, inserted, err := workerRepo.InsertSystemMessage(ctx, thPlain, "should be ignored", ev, nil, nil, nil, now)
		if err != nil {
			t.Fatalf("InsertSystemMessage(%s): %v", ev, err)
		}
		if inserted || msgID != 0 {
			t.Fatalf("InsertSystemMessage(%s) on closed thread = (%d, %v), want (0, false)", ev, msgID, inserted)
		}
	}
}

func TestUpdateHandoffRescueLaunchAtomicConflictGuard(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, _, _, agentAID, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)

	var handoffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, requested_at, due_at, trigger_kind
		) VALUES ($1, $2, 'handoff_note', 'operator', 'Odea', $3, $4, $5, 'auto')
		RETURNING id
	`, sessAID, agentAID, userID, now, now.Add(15*time.Minute)).Scan(&handoffID); err != nil {
		t.Fatalf("insert handoff: %v", err)
	}

	workerRepo := postgres.NewWorkerRepo(pool)
	act1, err := workerRepo.CreateWorkerAction(ctx, domain.Action{
		Type:            "agora/host.session.spawn",
		TargetSessionID: &sessAID,
		RequesterKind:   "operator",
		RequesterHandle: "Odea",
		State:           domain.ActionStateRequested,
		RequestedAt:     now,
	})
	if err != nil {
		t.Fatalf("create action 1: %v", err)
	}
	act2, err := workerRepo.CreateWorkerAction(ctx, domain.Action{
		Type:            "agora/host.session.spawn",
		TargetSessionID: &sessAID,
		RequesterKind:   "operator",
		RequesterHandle: "Odea",
		State:           domain.ActionStateRequested,
		RequestedAt:     now,
	})
	if err != nil {
		t.Fatalf("create action 2: %v", err)
	}

	// First concurrent worker wins.
	ok1, err := workerRepo.UpdateHandoffRescueLaunch(ctx, handoffID, "rescue note 1", act1.ID, now)
	if err != nil {
		t.Fatalf("first UpdateHandoffRescueLaunch: %v", err)
	}
	if !ok1 {
		t.Fatalf("first UpdateHandoffRescueLaunch = false, want true")
	}

	// Second concurrent worker sees rowsAffected == 0 -> returns false.
	ok2, err := workerRepo.UpdateHandoffRescueLaunch(ctx, handoffID, "rescue note 2", act2.ID, now.Add(time.Second))
	if err != nil {
		t.Fatalf("second UpdateHandoffRescueLaunch: %v", err)
	}
	if ok2 {
		t.Fatalf("second UpdateHandoffRescueLaunch = true, want false")
	}

	// Verify handoff still points to act1.
	var storedActionID int64
	var storedState string
	if err := pool.QueryRow(ctx, `
		SELECT state, action_id FROM handoffs WHERE id = $1
	`, handoffID).Scan(&storedState, &storedActionID); err != nil {
		t.Fatalf("query handoff: %v", err)
	}
	if storedState != "launch" || storedActionID != act1.ID {
		t.Fatalf("handoff = (%q, %d), want ('launch', %d)", storedState, storedActionID, act1.ID)
	}
}
