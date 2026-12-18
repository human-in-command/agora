package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestSessionTurnCutMigration000061 upgrades a populated database from pre-000061,
// re-runs 000061 for idempotency, and checks the facts it adds: a failed turn keeps
// its kind (closed list), a new failure erases an old wait, a successful turn
// clears both, and the relay's two writers touch only their own column.
func TestSessionTurnCutMigration000061(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000061_")); err != nil {
		t.Fatalf("migrate pre-000061: %v", err)
	}
	var userID, machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner61', 'Owner', 'owner61@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box61', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 's0061', 'gemini', 'poll', now(), now()) RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000061: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000061_session_turn_cut.sql")
	if err != nil {
		t.Fatalf("read 000061: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000061: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET turn_failure_kind = 'banana' WHERE id = $1`, sessionID); err == nil {
		t.Fatal("CHECK must reject a kind outside the closed list")
	}

	read := func() (kind *string, wait *time.Time) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT turn_failure_kind, turn_wait_until FROM sessions WHERE id = $1`, sessionID).Scan(&kind, &wait); err != nil {
			t.Fatalf("read session: %v", err)
		}
		return kind, wait
	}
	if k, w := read(); k != nil || w != nil {
		t.Fatalf("an existing session has no cut: kind=%v wait=%v", k, w)
	}

	repo := postgres.NewOrchestrationRepo(pool)
	worker := postgres.NewWorkerRepo(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)

	if err := repo.SetTurnFailureBlockage(ctx, sessionID, "You've hit your limit", "quota", now); err != nil {
		t.Fatalf("SetTurnFailureBlockage: %v", err)
	}
	until := now.Add(5 * time.Minute)
	if err := worker.SetSessionTurnWait(ctx, sessionID, until); err != nil {
		t.Fatalf("SetSessionTurnWait: %v", err)
	}
	if k, w := read(); k == nil || *k != "quota" || w == nil || !w.Equal(until) {
		t.Fatalf("after cut and wait: kind=%v wait=%v", k, w)
	}
	// The relay ends the cut once the session was woken; the next failure starts anew.
	if err := worker.ClearSessionTurnCut(ctx, sessionID); err != nil {
		t.Fatalf("ClearSessionTurnCut: %v", err)
	}
	if k, w := read(); k != nil || w != nil {
		t.Fatalf("after ClearSessionTurnCut: kind=%v wait=%v", k, w)
	}
	if err := repo.SetTurnFailureBlockage(ctx, sessionID, "You've hit your limit", "quota", now); err != nil {
		t.Fatal(err)
	}
	if err := worker.SetSessionTurnWait(ctx, sessionID, until); err != nil {
		t.Fatal(err)
	}
	// A new failure erases the old wait.
	if err := repo.SetTurnFailureBlockage(ctx, sessionID, "You've hit your limit again", "quota", now); err != nil {
		t.Fatal(err)
	}
	if k, w := read(); k == nil || *k != "quota" || w != nil {
		t.Fatalf("a new failure must erase the wait: kind=%v wait=%v", k, w)
	}
	// A successful turn clears the kind and the wait.
	if err := worker.SetSessionTurnWait(ctx, sessionID, until); err != nil {
		t.Fatal(err)
	}
	if err := repo.ClearTurnBlockage(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	if k, w := read(); k != nil || w != nil {
		t.Fatalf("a successful turn must clear the cut: kind=%v wait=%v", k, w)
	}
}
