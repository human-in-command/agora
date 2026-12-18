package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// TestThreadPresenceFactsAndNoAgentClose seeds three open threads — one whose
// agent session ended long ago, one with a live session, one that never had an
// agent — and checks the facts the rule reads, the close, and the wake-up stop.
func TestThreadPresenceFactsAndNoAgentClose(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := func(dest *int64, query string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, query, args...).Scan(dest); err != nil {
			t.Fatalf("seed: %v\n%s", err, query)
		}
	}
	var userID, machineID, agentID, gone, live, never, endedSession, liveSession int64
	seed(&userID, `INSERT INTO users (login, display_name, email) VALUES ('presence-owner', 'Presence Owner', 'presence-owner@example.test') RETURNING id`)
	seed(&machineID, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box', 'machine') RETURNING id`, userID)
	seed(&agentID, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'worker', 'demo') RETURNING id`, machineID)
	thread := `INSERT INTO threads (subject, owner_user_id, created_by, scope) VALUES ($3, $1, $2, 'personal') RETURNING id`
	seed(&gone, thread, userID, agentID, "gone thread")
	seed(&live, thread, userID, agentID, "live thread")
	seed(&never, thread, userID, agentID, "never thread")
	seed(&endedSession, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, ended_at, end_reason) VALUES ($1, 'aaaa1', 'acp', 'poll', now() - interval '30 hours', 'detached') RETURNING id`, agentID)
	seed(&liveSession, `INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'aaaa2', 'acp', 'poll') RETURNING id`, agentID)
	say := func(threadID, sessionID int64) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content) VALUES ($1, $2, 'message', $3, $4, 'hello')`, threadID, userID, agentID, sessionID); err != nil {
			t.Fatalf("seed message: %v", err)
		}
	}
	say(gone, endedSession)
	say(live, liveSession)
	if _, err := pool.Exec(ctx, `INSERT INTO wakeups (thread_id, number, body, first_fire_at, ends_at, next_fire_at, set_by_agent) VALUES ($1, 1, 'Monday watch', now() + interval '1 day', now() + interval '30 days', now() + interval '1 day', $2)`, gone, agentID); err != nil {
		t.Fatalf("seed wakeup: %v", err)
	}

	repo := postgres.NewWorkerRepo(pool)
	all, err := repo.ListThreadPresenceFacts(ctx, 0)
	if err != nil || len(all) != 3 {
		t.Fatalf("facts = (%d, %v), want 3 open threads", len(all), err)
	}
	now := time.Now().UTC()
	want := map[int64]bool{gone: true, live: false, never: false}
	for _, f := range all {
		if got := domain.ShouldCloseForNoAgent(f.Facts, now, domain.NoAgentCloseAfter); got != want[f.ThreadID] {
			t.Errorf("thread %d: ShouldClose = %v, want %v (%+v)", f.ThreadID, got, want[f.ThreadID], f.Facts)
		}
	}

	ok, err := repo.CloseThreadNoAgent(ctx, gone, now)
	if err != nil || !ok {
		t.Fatalf("close = (%v, %v)", ok, err)
	}
	var state, reason string
	if err := pool.QueryRow(ctx, `SELECT state, closed_reason FROM threads WHERE id = $1`, gone).Scan(&state, &reason); err != nil || state != "closed" || reason != "no_agent" {
		t.Fatalf("thread = (%s, %s, %v), want closed / no_agent", state, reason, err)
	}
	cancelled, err := repo.StopThreadWakeups(ctx, gone, "thread_closed", now)
	if err != nil || len(cancelled) != 1 || cancelled[0].Number != 1 || cancelled[0].Body != "Monday watch" {
		t.Fatalf("stopped wake-ups = (%+v, %v)", cancelled, err)
	}
	if again, _ := repo.CloseThreadNoAgent(ctx, gone, now); again {
		t.Error("a closed thread must not close twice")
	}
	if _, _, err := repo.InsertSystemMessage(ctx, gone, domain.NoAgentCloseLine(cancelled), "closed_no_agent", []byte(`{}`), nil, nil, now); err != nil {
		t.Fatalf("the close line must be allowed on the closed thread: %v", err)
	}
	var lines int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE thread_id = $1 AND event = 'closed_no_agent'`, gone).Scan(&lines); err != nil || lines != 1 {
		t.Fatalf("close lines = (%d, %v), want 1", lines, err)
	}
}
