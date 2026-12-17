package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type recordingEventBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *recordingEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *recordingEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

func (b *recordingEventBus) Close() error { return nil }

func (b *recordingEventBus) hasChannelEvent(channel, evType string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ev := range b.events {
		if ev.Channel == channel && ev.Type == evType {
			return true
		}
	}
	return false
}

func (b *recordingEventBus) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = nil
}

func TestMessagingParitySuite(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	bus := &recordingEventBus{}

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	svc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)

	userA, err := authRepo.CreateUser(ctx, domain.User{
		Login: "alice_parity", DisplayName: "Alice", Email: "alice.parity@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create userA: %v", err)
	}
	userB, err := authRepo.CreateUser(ctx, domain.User{
		Login: "bob_parity", DisplayName: "Bob", Email: "bob.parity@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create userB: %v", err)
	}

	machA, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: userA.ID, Name: "host-a", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machA: %v", err)
	}
	machB, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: userB.ID, Name: "host-b", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machB: %v", err)
	}

	agentA1, err := sessionRepo.GetOrCreateAgent(ctx, machA.ID, "gemini", "agent-a1", "repo", now)
	if err != nil {
		t.Fatalf("agentA1: %v", err)
	}
	agentA2, err := sessionRepo.GetOrCreateAgent(ctx, machA.ID, "codex", "agent-a2", "repo", now)
	if err != nil {
		t.Fatalf("agentA2: %v", err)
	}
	agentB1, err := sessionRepo.GetOrCreateAgent(ctx, machB.ID, "claude", "agent-b1", "repo", now)
	if err != nil {
		t.Fatalf("agentB1: %v", err)
	}

	sessA1, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentA1.ID, Code: "p1a11", Adapter: "gemini", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("sessA1: %v", err)
	}
	sessA1Alt, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentA1.ID, Code: "p1a12", Adapter: "gemini", WakeMode: "poll", StartedAt: now.Add(time.Second),
	})
	if err != nil {
		t.Fatalf("sessA1Alt: %v", err)
	}
	sessA2, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentA2.ID, Code: "p1a21", Adapter: "codex", WakeMode: "poll", StartedAt: now.Add(2 * time.Second),
	})
	if err != nil {
		t.Fatalf("sessA2: %v", err)
	}
	sessB1, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentB1.ID, Code: "p1b11", Adapter: "claude", WakeMode: "poll", StartedAt: now.Add(3 * time.Second),
	})
	if err != nil {
		t.Fatalf("sessB1: %v", err)
	}

	actorA1 := domain.Actor{Kind: domain.ActorSession, UserID: userA.ID, MachineID: machA.ID, AgentID: agentA1.ID, SessionID: sessA1.ID}
	actorA1Alt := domain.Actor{Kind: domain.ActorSession, UserID: userA.ID, MachineID: machA.ID, AgentID: agentA1.ID, SessionID: sessA1Alt.ID}
	actorA2 := domain.Actor{Kind: domain.ActorSession, UserID: userA.ID, MachineID: machA.ID, AgentID: agentA2.ID, SessionID: sessA2.ID}
	opA := domain.Actor{Kind: domain.ActorOperator, UserID: userA.ID}

	// 1. Team announcement EventBus wakeup to off-thread active listening liaison.
	t.Run("team announcement wakes off-thread listening liaison machine", func(t *testing.T) {
		var orgID, teamID int64
		if err := pool.QueryRow(ctx, `INSERT INTO organizations (name) VALUES ('Parity Org') RETURNING id`).Scan(&orgID); err != nil {
			t.Fatalf("insert org: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO teams (organization_id, name) VALUES ($1, 'Parity Team') RETURNING id`, orgID).Scan(&teamID); err != nil {
			t.Fatalf("insert team: %v", err)
		}
		for _, uid := range []int64{userA.ID, userB.ID} {
			if _, err := pool.Exec(ctx, `INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'member')`, orgID, uid); err != nil {
				t.Fatalf("insert membership: %v", err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, teamID, uid); err != nil {
				t.Fatalf("insert team_member: %v", err)
			}
		}
		// Announcer liaison on machA (direction=both) and off-thread listening liaison on machB (direction=listen).
		if err := msgRepo.UpsertTeamAvailability(ctx, agentA1.ID, teamID, "both", userA.ID, &sessA1.ID, now); err != nil {
			t.Fatalf("availability A1: %v", err)
		}
		if err := msgRepo.UpsertTeamAvailability(ctx, agentB1.ID, teamID, "listen", userB.ID, &sessB1.ID, now); err != nil {
			t.Fatalf("availability B1: %v", err)
		}

		teamThread, err := svc.CreateThread(ctx, opA, app.CreateThreadInput{
			Subject: "Team announcements",
			TeamID:  &teamID,
		})
		if err != nil {
			t.Fatalf("create team thread: %v", err)
		}
		if _, _, err := msgRepo.AddParticipant(ctx, domain.ThreadParticipant{
			ThreadID:  teamThread.ID,
			AgentID:   agentA1.ID,
			SessionID: &sessA1.ID,
			Role:      domain.ParticipantRoleMember,
			JoinedAt:  now,
		}); err != nil {
			t.Fatalf("add announcer participant: %v", err)
		}

		bus.reset()
		if _, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
			ThreadID:     teamThread.ID,
			Content:      "Need help from any listening liaison.",
			Announcement: true,
		}); err != nil {
			t.Fatalf("post team announcement: %v", err)
		}
		wantChan := fmt.Sprintf("machine_%d", machB.ID)
		if !bus.hasChannelEvent(wantChan, "request_created") {
			t.Fatalf("expected request_created on off-thread liaison channel %s, got events: %+v", wantChan, bus.events)
		}
	})

	// 2. JoinThread + LeaveThread for human operator (system notices, event_data, EventBus).
	t.Run("human join and leave emit system notices with structured event_data", func(t *testing.T) {
		th, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
			Subject:      "Human join/leave notice test",
			Participants: []string{"agent-a2@host-a"},
			Access:       domain.ThreadAccessFree,
		})
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}

		bus.reset()
		joinRes, err := svc.JoinThread(ctx, opA, th.ID, "")
		if err != nil {
			t.Fatalf("opA JoinThread: %v", err)
		}
		if !joinRes.Added {
			t.Fatal("expected opA to be newly added")
		}
		if !bus.hasChannelEvent(fmt.Sprintf("thread_%d", th.ID), "message_created") {
			t.Fatalf("expected message_created on thread_%d after join", th.ID)
		}
		if !bus.hasChannelEvent(fmt.Sprintf("machine_%d", machA.ID), "participant_added") {
			t.Fatalf("expected participant_added on machine_%d after join", machA.ID)
		}

		var joinContent, joinEvent string
		var joinDataRaw []byte
		if err := pool.QueryRow(ctx, `
			SELECT content, event, event_data
			FROM messages
			WHERE thread_id = $1 AND event = 'joined'
			ORDER BY id DESC LIMIT 1
		`, th.ID).Scan(&joinContent, &joinEvent, &joinDataRaw); err != nil {
			t.Fatalf("query joined system message: %v", err)
		}
		if joinContent != "alice_parity@agora came on its own." {
			t.Fatalf("joined content = %q", joinContent)
		}
		var joinData map[string]any
		if err := json.Unmarshal(joinDataRaw, &joinData); err != nil {
			t.Fatalf("unmarshal join event_data: %v", err)
		}
		if joinData["who"] != "alice_parity@agora" || joinData["by"] != "human" {
			t.Fatalf("unexpected join event_data: %v", joinData)
		}

		// Agent session joining must seed its receipt >= its own joined system message.
		if _, err := svc.JoinThread(ctx, actorA1Alt, th.ID, "reading the thread on my own"); err != nil {
			t.Fatalf("actorA1Alt JoinThread: %v", err)
		}
		var selfJoinMsgID int64
		var selfJoinData []byte
		if err := pool.QueryRow(ctx, `
			SELECT id, event_data FROM messages WHERE thread_id = $1 AND event = 'joined' ORDER BY id DESC LIMIT 1
		`, th.ID).Scan(&selfJoinMsgID, &selfJoinData); err != nil {
			t.Fatalf("query self join msg id: %v", err)
		}
		// The line stores the session it speaks of: an agent is not a session, and
		// the role it reads is the one of that session (#943).
		var selfJoinEvent map[string]any
		if err := json.Unmarshal(selfJoinData, &selfJoinEvent); err != nil {
			t.Fatalf("unmarshal self join event_data: %v", err)
		}
		if got, ok := selfJoinEvent["session_id"].(float64); !ok || int64(got) != sessA1Alt.ID {
			t.Fatalf("self join session_id = %v, want %d", selfJoinEvent["session_id"], sessA1Alt.ID)
		}
		receiptUpto, err := msgRepo.GetThreadReceiptUpto(ctx, sessA1Alt.ID, th.ID)
		if err != nil {
			t.Fatalf("get receipt upto: %v", err)
		}
		if receiptUpto < selfJoinMsgID {
			t.Fatalf("joining session receipt_upto=%d < self joined msg id=%d", receiptUpto, selfJoinMsgID)
		}

		// Human operator leaves with a reason.
		bus.reset()
		leaveRes, err := svc.LeaveThread(ctx, opA, th.ID, "stepping back")
		if err != nil {
			t.Fatalf("opA LeaveThread: %v", err)
		}
		if leaveRes.SystemMessageID == 0 {
			t.Fatal("expected non-zero system message ID on open thread leave")
		}
		if !bus.hasChannelEvent(fmt.Sprintf("thread_%d", th.ID), "message_created") {
			t.Fatalf("expected message_created on thread_%d after leave", th.ID)
		}

		var leftDataRaw []byte
		if err := pool.QueryRow(ctx, `
			SELECT event_data FROM messages WHERE id = $1
		`, leaveRes.SystemMessageID).Scan(&leftDataRaw); err != nil {
			t.Fatalf("query left event_data: %v", err)
		}
		var leftData map[string]any
		if err := json.Unmarshal(leftDataRaw, &leftData); err != nil {
			t.Fatalf("unmarshal left event_data: %v", err)
		}
		if leftData["who"] != "alice_parity@agora" || leftData["reason"] != "stepping back" || leftData["by"] != "human" {
			t.Fatalf("unexpected left event_data: %v", leftData)
		}
	})

	// 3. LeaveThread creator transfer, mandate lifting + decision trace, closed vs archived threads.
	t.Run("leave thread transfers creator, lifts mandate, allows closed and rejects archived", func(t *testing.T) {
		th, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
			Subject:      "Creator and mandate leave test",
			Participants: []string{"agent-a2@host-a"},
			Access:       domain.ThreadAccessFree,
		})
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}
		// Assign fixed mandate to creator session A1.
		if _, err := pool.Exec(ctx, `
			UPDATE threads
			SET mandate_mode = 'fixed',
			    mandate_holder = $2,
			    mandate_session = $3,
			    mandate_since = $4
			WHERE id = $1
		`, th.ID, agentA1.ID, sessA1.ID, now); err != nil {
			t.Fatalf("set fixed mandate: %v", err)
		}

		// Creator A1 leaves: creator must transfer to A2, mandate lifted + decision recorded.
		leaveRes, err := svc.LeaveThread(ctx, actorA1, th.ID, "handing over")
		if err != nil {
			t.Fatalf("creator LeaveThread: %v", err)
		}
		if !leaveRes.MandateLifted {
			t.Fatal("expected MandateLifted=true")
		}
		if leaveRes.CreatorPassedTo == "" {
			t.Fatal("expected non-empty CreatorPassedTo")
		}

		var createdBy int64
		var createdSess, mandateHolder, mandateSess *int64
		var mandateMode string
		if err := pool.QueryRow(ctx, `
			SELECT created_by, created_session, mandate_mode, mandate_holder, mandate_session
			FROM threads WHERE id = $1
		`, th.ID).Scan(&createdBy, &createdSess, &mandateMode, &mandateHolder, &mandateSess); err != nil {
			t.Fatalf("query thread after creator leave: %v", err)
		}
		if createdBy != agentA2.ID || createdSess == nil || *createdSess != sessA2.ID {
			t.Fatalf("creator not transferred to A2/sessA2: created_by=%d created_session=%v", createdBy, createdSess)
		}
		if mandateMode != "floating" || mandateHolder != nil || mandateSess != nil {
			t.Fatalf("mandate not cleared: mode=%q holder=%v session=%v", mandateMode, mandateHolder, mandateSess)
		}
		var succRole string
		if err := pool.QueryRow(ctx, `
			SELECT role FROM thread_participants WHERE thread_id = $1 AND agent_id = $2 AND session_id = $3
		`, th.ID, agentA2.ID, sessA2.ID).Scan(&succRole); err != nil {
			t.Fatalf("query successor role: %v", err)
		}
		if succRole != domain.ParticipantRoleCreator {
			t.Fatalf("successor role = %q, want %q", succRole, domain.ParticipantRoleCreator)
		}
		var decisionCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM decisions WHERE thread_id = $1 AND kind = 'mandate'
		`, th.ID).Scan(&decisionCount); err != nil {
			t.Fatalf("query mandate decisions: %v", err)
		}
		if decisionCount != 1 {
			t.Fatalf("mandate decisions count = %d, want 1", decisionCount)
		}

		// Re-join A1, close the thread, then A1 leaves the closed thread cleanly without posting a system line.
		if _, err := svc.JoinThread(ctx, actorA1, th.ID, "re-joining to close the thread"); err != nil {
			t.Fatalf("re-join A1: %v", err)
		}
		if _, err := svc.CloseThread(ctx, actorA2, app.CloseThreadInput{
			ThreadID:   th.ID,
			Conclusion: "Done.",
		}); err != nil {
			t.Fatalf("close thread: %v", err)
		}
		closedLeave, err := svc.LeaveThread(ctx, actorA1, th.ID, "leaving closed thread")
		if err != nil {
			t.Fatalf("leave closed thread: %v", err)
		}
		if closedLeave.SystemMessageID != 0 {
			t.Fatalf("expected no system message on closed thread leave, got %d", closedLeave.SystemMessageID)
		}

		// Archive the thread and verify leaving is refused with 409 thread_archived.
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'archived', archived_at = $2 WHERE id = $1`, th.ID, now); err != nil {
			t.Fatalf("archive thread: %v", err)
		}
		_, err = svc.LeaveThread(ctx, actorA2, th.ID, "cannot leave archived")
		var ref *domain.Refusal
		if !errors.As(err, &ref) || ref.Status != 409 || ref.Code != apiv3.CodeThreadArchived {
			t.Fatalf("expected 409 thread_archived on archived thread leave, got %v", err)
		}
	})

	// 4. Reactions parity: label shortcuts, single emoji, no self-reaction, no system line, no deleted message.
	t.Run("reactions parity rules", func(t *testing.T) {
		th, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
			Subject:      "Reactions parity test",
			Participants: []string{"agent-a2@host-a"},
		})
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}
		msg, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
			ThreadID: th.ID,
			Content:  "Great progress on the migration.",
		})
		if err != nil {
			t.Fatalf("post message: %v", err)
		}

		// Shortcut resolution: "merci" -> "🙏" by another participant.
		rxRes, err := svc.AddReaction(ctx, actorA2, app.ReactionInput{
			ThreadID:  th.ID,
			MessageID: msg.ID,
			Emoji:     "merci",
		})
		if err != nil {
			t.Fatalf("AddReaction(merci): %v", err)
		}
		if rxRes.Emoji != "🙏" {
			t.Fatalf("resolved emoji = %q, want 🙏", rxRes.Emoji)
		}

		// Self-reaction by same agent session -> 409 own_message.
		_, err = svc.AddReaction(ctx, actorA1, app.ReactionInput{
			ThreadID:  th.ID,
			MessageID: msg.ID,
			Emoji:     "bravo",
		})
		var ref *domain.Refusal
		if !errors.As(err, &ref) || ref.Status != 409 || ref.Code != apiv3.CodeOwnMessage {
			t.Fatalf("expected 409 own_message on self-reaction, got %v", err)
		}

		// Invalid plain text -> 422 invalid_field.
		_, err = svc.AddReaction(ctx, actorA2, app.ReactionInput{
			ThreadID:  th.ID,
			MessageID: msg.ID,
			Emoji:     "plain-text",
		})
		if !errors.As(err, &ref) || ref.Status != 422 || ref.Code != apiv3.CodeInvalidField {
			t.Fatalf("expected 422 invalid_field on plain text reaction, got %v", err)
		}

		// System line -> 409 system_line.
		var sysMsgID int64
		if err := pool.QueryRow(ctx, `
			SELECT id FROM messages WHERE thread_id = $1 AND kind = 'system' ORDER BY id ASC LIMIT 1
		`, th.ID).Scan(&sysMsgID); err != nil {
			t.Fatalf("query system message: %v", err)
		}
		_, err = svc.AddReaction(ctx, actorA2, app.ReactionInput{
			ThreadID:  th.ID,
			MessageID: sysMsgID,
			Emoji:     "👍",
		})
		if !errors.As(err, &ref) || ref.Status != 409 || ref.Code != "system_line" {
			t.Fatalf("expected 409 system_line, got %v", err)
		}

		// Deleted / tombstone message -> 409 message_erased.
		if _, err := pool.Exec(ctx, `UPDATE messages SET deleted_at = $2, deleted_reason = 'erased' WHERE id = $1`, msg.ID, now); err != nil {
			t.Fatalf("mark message deleted: %v", err)
		}
		_, err = svc.AddReaction(ctx, actorA2, app.ReactionInput{
			ThreadID:  th.ID,
			MessageID: msg.ID,
			Emoji:     "👏",
		})
		if !errors.As(err, &ref) || ref.Status != 409 || ref.Code != apiv3.CodeMessageErased {
			t.Fatalf("expected 409 message_erased, got %v", err)
		}
	})

	// 5. Wakeups parity: French time "14h30", times=600, synchronous stop on CloseThread.
	t.Run("wakeups French time, high times cap, and synchronous stop on close", func(t *testing.T) {
		th, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
			Subject:      "Wakeups parity test",
			Participants: []string{"agent-a2@host-a"},
		})
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}
		timesVal := 600
		wkRes, err := svc.CreateWakeup(ctx, actorA1, app.CreateWakeupInput{
			ThreadID:      th.ID,
			Body:          "Check status",
			To:            "14h30",
			EveryInterval: "1h",
			Times:         &timesVal,
		})
		if err != nil {
			t.Fatalf("CreateWakeup(14h30, times=600): %v", err)
		}
		if wkRes.Wakeup.State != domain.WakeupStateActive {
			t.Fatalf("wakeup state = %q, want active", wkRes.Wakeup.State)
		}

		if _, err := svc.CloseThread(ctx, actorA1, app.CloseThreadInput{
			ThreadID:   th.ID,
			Conclusion: "Closing thread with active wakeup.",
		}); err != nil {
			t.Fatalf("CloseThread: %v", err)
		}

		var state, endReason string
		var nextFire, finishedAt *time.Time
		if err := pool.QueryRow(ctx, `
			SELECT state, COALESCE(end_reason, ''), next_fire_at, finished_at
			FROM wakeups WHERE id = $1
		`, wkRes.Wakeup.ID).Scan(&state, &endReason, &nextFire, &finishedAt); err != nil {
			t.Fatalf("query wakeup after close: %v", err)
		}
		if state != domain.WakeupStateStopped || endReason != "thread_closed" || nextFire != nil || finishedAt == nil {
			t.Fatalf("wakeup not synchronously stopped on close: state=%q end_reason=%q next_fire=%v finished_at=%v",
				state, endReason, nextFire, finishedAt)
		}
	})
}
