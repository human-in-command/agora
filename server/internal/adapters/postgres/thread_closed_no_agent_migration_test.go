package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestThreadClosedNoAgentMigration000063 upgrades a database holding a cold
// closed thread: it keeps its reason, the new reason and event are accepted,
// an unknown one is still refused, and re-running the migration keeps the data.
func TestThreadClosedNoAgentMigration000063(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000063_")); err != nil {
		t.Fatalf("migrate pre-000063: %v", err)
	}
	var userID, machineID, agentID, threadID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('close-owner', 'Close Owner', 'close-owner@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'author', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, state, closed_at, closed_reason, scope, owner_user_id)
		VALUES ('migration check', $1, 'closed', now(), 'cold', 'personal', $2) RETURNING id
	`, agentID, userID).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000063: %v", err)
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT closed_reason FROM threads WHERE id = $1`, threadID).Scan(&reason); err != nil || reason != "cold" {
		t.Fatalf("existing closed_reason = (%q, %v), want cold", reason, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE threads SET closed_reason = 'no_agent' WHERE id = $1`, threadID); err != nil {
		t.Fatalf("no_agent reason must be accepted: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE threads SET closed_reason = 'other' WHERE id = $1`, threadID); err == nil {
		t.Fatal("an unknown close reason must still be refused")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO messages (thread_id, owner_user_id, kind, content, event) VALUES ($1, $2, 'system', 'closed', 'closed_no_agent')`, threadID, userID); err != nil {
		t.Fatalf("closed_no_agent event must be accepted: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000063_thread_closed_no_agent.sql")
	if err != nil {
		t.Fatalf("read 000063: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000063: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT closed_reason FROM threads WHERE id = $1`, threadID).Scan(&reason); err != nil || reason != "no_agent" {
		t.Fatalf("closed_reason after idempotent re-run = (%q, %v), want no_agent", reason, err)
	}
}
