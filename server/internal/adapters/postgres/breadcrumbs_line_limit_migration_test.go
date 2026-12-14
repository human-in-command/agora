package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

func TestBreadcrumbsLineLimitMigration000053(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000053_")); err != nil {
		t.Fatalf("migrate pre-000053: %v", err)
	}
	var userID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('line-owner', 'Line Owner', 'line-owner@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator) VALUES ($1, 'line-box', 'machine', TRUE) RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, name, agent_type, repo) VALUES ($1, 'line-agent', 'claude-code', 'example/repo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO breadcrumbs (to_agent, kind, line) VALUES ($1, 'signal', $2)`, agentID, strings.Repeat("x", 201)); err == nil {
		t.Fatal("expected pre-upgrade breadcrumb constraint to reject a 201-character line")
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000053: %v", err)
	}
	line := strings.Repeat("x", 2000)
	if _, err := pool.Exec(ctx, `INSERT INTO breadcrumbs (to_agent, kind, line) VALUES ($1, 'signal', $2)`, agentID, line); err != nil {
		t.Fatalf("insert 2000-character line: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO breadcrumbs (to_agent, kind, line) VALUES ($1, 'signal', $2)`, agentID, line+"x"); err == nil {
		t.Fatal("expected 2001-character line to violate constraint")
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("rerun migration: %v", err)
	}
}
