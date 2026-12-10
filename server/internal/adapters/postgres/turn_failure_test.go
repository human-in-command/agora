package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestTurnFailureWrites checks that a spawn already reported done can be failed
// once, and that a session that cannot be woken is said in the open thread that
// last moved, once until it writes again.
func TestTurnFailureWrites(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	owner, err := postgres.NewAuthRepo(pool).CreateUser(ctx, domain.User{Login: "turn_owner", DisplayName: "Owner", Email: "owner@example.test", State: "active"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := postgres.NewMachineRepo(pool).CreateMachine(ctx, domain.Machine{OwnerUserID: owner.ID, Name: "turn-1", Kind: "machine", CreatedAt: now})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	sessions := postgres.NewSessionRepo(pool)
	agent, err := sessions.GetOrCreateAgent(ctx, mach.ID, "gemini", "builder", "agora", now)
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	sess, err := sessions.CreateSession(ctx, domain.Session{AgentID: agent.ID, Code: "abcde", Adapter: "gemini", WakeMode: "poll", StartedAt: now})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	newThread := func(state string, activity time.Time) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, owner_user_id, created_by, state, closed_at, scope, last_activity_at)
			VALUES ('Thread', $1, $2, $3, CASE WHEN $3::text = 'closed' THEN $4::timestamptz END, 'personal', $4) RETURNING id
		`, owner.ID, agent.ID, state, activity).Scan(&id); err != nil {
			t.Fatalf("create thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'member', $4)
		`, id, agent.ID, sess.ID, now); err != nil {
			t.Fatalf("join thread: %v", err)
		}
		return id
	}
	newThread("open", now)
	recent := newThread("open", now.Add(time.Hour))
	newThread("closed", now.Add(2*time.Hour))

	repo := postgres.NewOrchestrationRepo(pool)
	want := func(step string, id int64) {
		t.Helper()
		if got, err := repo.ThreadForWakeFailure(ctx, sess.ID); err != nil || got != id {
			t.Fatalf("%s: thread %d (%v), want %d", step, got, err, id)
		}
	}
	want("first failure", recent)
	if _, err := repo.PostThreadSystemMessage(ctx, recent, "cannot be woken", "invited",
		fmt.Appendf(nil, `{"by": "wake_failed", "session_id": %d}`, sess.ID), now.Add(2*time.Hour)); err != nil {
		t.Fatalf("post line: %v", err)
	}
	newThread("open", now.Add(3*time.Hour))
	want("already said, even with a newer thread", 0)
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		SELECT id, owner_user_id, 'message', $2, $3, 'back', $4 FROM threads WHERE id = $1
	`, recent, agent.ID, sess.ID, now.Add(4*time.Hour)); err != nil {
		t.Fatalf("write message: %v", err)
	}
	if got, err := repo.ThreadForWakeFailure(ctx, sess.ID); err != nil || got == 0 {
		t.Fatalf("it wrote since, a new failure must be said: %d (%v)", got, err)
	}

	act, err := repo.CreateAction(ctx, domain.Action{
		Type: domain.ActionTypeSessionSpawn, TargetSessionID: &sess.ID, RequesterKind: "agent", RequesterAgentID: &agent.ID, RequesterHandle: "builder@turn-1",
		State: domain.ActionStateDone, Parameters: []byte(`{}`), Result: []byte(`{"job":"j"}`), RequestedAt: now, FinishedAt: &now,
	})
	if err != nil {
		t.Fatalf("create action: %v", err)
	}
	for _, first := range []bool{true, false} {
		if failed, err := repo.FailSpawnAction(ctx, act.ID, []byte(`{"detail":"why"}`), now); err != nil || failed != first {
			t.Fatalf("fail spawn: %v (%v), want %v", failed, err, first)
		}
	}
	act, err = repo.GetActionByID(ctx, act.ID)
	if err != nil || act.State != domain.ActionStateFailed {
		t.Fatalf("spawn state %q (%v), want failed", act.State, err)
	}
}

// TestFirstTurnFailureFailsOnlyASpawnThatWroteNothing checks both cases: the
// session of a spawn reported done wrote nothing, or had already written.
func TestFirstTurnFailureFailsOnlyASpawnThatWroteNothing(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	authRepo, machines, sessions := postgres.NewAuthRepo(pool), postgres.NewMachineRepo(pool), postgres.NewSessionRepo(pool)
	orch := postgres.NewOrchestrationRepo(pool)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })
	tx, clk := postgres.NewTxManager(pool), ports.NewFakeClock(now)
	msgSvc := app.NewMessagingService(tx, postgres.NewMessagingRepo(pool), authRepo, bus, clk)
	svc := app.NewOrchestrationService(tx, orch, machines, sessions, msgSvc, bus, clk)

	owner, err := authRepo.CreateUser(ctx, domain.User{Login: "first_owner", DisplayName: "Owner", Email: "owner@example.test", State: "active"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := machines.CreateMachine(ctx, domain.Machine{OwnerUserID: owner.ID, Name: "first-1", Kind: "machine", CreatedAt: now})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	agent, err := sessions.GetOrCreateAgent(ctx, mach.ID, "gemini", "builder", "agora", now)
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: owner.ID, MachineID: mach.ID, MachineName: mach.Name}

	for _, tc := range []struct {
		name, code string
		wrote      bool
		state      string
		lines      int
	}{
		{"wrote nothing", "abcde", false, domain.ActionStateFailed, 1},
		{"had written", "fghjk", true, domain.ActionStateDone, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "key-" + tc.code
			sess, err := sessions.CreateSession(ctx, domain.Session{AgentID: agent.ID, Code: tc.code, SessionKey: key, Adapter: "gemini", WakeMode: "poll", StartedAt: now})
			if err != nil {
				t.Fatalf("create session: %v", err)
			}
			var threadID int64
			if err := pool.QueryRow(ctx, `
				INSERT INTO threads (subject, owner_user_id, created_by, state, scope)
				VALUES ('Thread', $1, $2, 'open', 'personal') RETURNING id
			`, owner.ID, agent.ID).Scan(&threadID); err != nil {
				t.Fatalf("create thread: %v", err)
			}
			if _, err := pool.Exec(ctx, `
				INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')
			`, threadID, agent.ID, sess.ID); err != nil {
				t.Fatalf("join thread: %v", err)
			}
			if tc.wrote {
				if _, err := pool.Exec(ctx, `
					INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content)
					VALUES ($1, $2, 'message', $3, $4, 'at work')
				`, threadID, owner.ID, agent.ID, sess.ID); err != nil {
					t.Fatalf("write message: %v", err)
				}
			}
			act, err := orch.CreateAction(ctx, domain.Action{
				Type: domain.ActionTypeSessionSpawn, TargetSessionID: &sess.ID, RequesterKind: "agent",
				RequesterAgentID: &agent.ID, RequesterHandle: "builder@first-1", OriginThreadID: &threadID,
				State: domain.ActionStateDone, Parameters: []byte(`{"tool":"gemini"}`),
				Result: fmt.Appendf(nil, `{"session_id": %d}`, sess.ID), RequestedAt: now, FinishedAt: &now,
			})
			if err != nil {
				t.Fatalf("create action: %v", err)
			}

			res, err := svc.ReportTurnFailure(ctx, conn, app.TurnFailureInput{SessionKey: key, Cause: "connection lost", FirstTurn: true})
			if err != nil || res.Wait != tc.wrote || res.Said == tc.wrote {
				t.Fatalf("report: %+v (%v)", res, err)
			}
			if act, err = orch.GetActionByID(ctx, act.ID); err != nil || act.State != tc.state {
				t.Fatalf("spawn state %q (%v), want %q", act.State, err, tc.state)
			}
			var lines int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE thread_id = $1 AND event = 'launch_failed'`, threadID).Scan(&lines); err != nil || lines != tc.lines {
				t.Fatalf("%d launch_failed lines (%v), want %d", lines, err, tc.lines)
			}
		})
	}
}
