package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestAutoSuccessorExcludedClearedMigration000059 upgrades a populated
// database from pre-000059, re-runs 000059 for idempotency, and verifies that
// every session's auto_successor_excluded flag is cleared to FALSE.
func TestAutoSuccessorExcludedClearedMigration000059(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000059_")); err != nil {
		t.Fatalf("migrate pre-000059: %v", err)
	}

	var userID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner59', 'Owner', 'owner59@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box59', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	seedSession := func(code string, excluded bool) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, auto_successor_excluded)
			VALUES ($1, $2, 'gemini', 'poll', now(), now(), $3) RETURNING id
		`, agentID, code, excluded).Scan(&id); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return id
	}
	marked := seedSession("s1059", true)
	plain := seedSession("s2059", false)

	// Apply 000059 and re-run it to verify idempotency.
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000059: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000059_clear_session_auto_successor_excluded.sql")
	if err != nil {
		t.Fatalf("read 000059: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000059: %v", err)
	}

	readExcluded := func(id int64) bool {
		t.Helper()
		var excluded bool
		if err := pool.QueryRow(ctx, `SELECT auto_successor_excluded FROM sessions WHERE id = $1`, id).Scan(&excluded); err != nil {
			t.Fatalf("read session %d: %v", id, err)
		}
		return excluded
	}
	if readExcluded(marked) {
		t.Fatal("marked session must be cleared to FALSE by 000059")
	}
	if readExcluded(plain) {
		t.Fatal("plain session must stay FALSE after 000059")
	}
}
