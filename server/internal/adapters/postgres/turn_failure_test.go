package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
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
