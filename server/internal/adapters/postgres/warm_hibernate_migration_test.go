package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestWarmHibernateMigration000050 upgrades a populated database to add warm
// hibernation settings on users and 'hibernated'/'hibernate' values on handoffs,
// verifies CHECK bounds and defaults, and proves re-running the migration is an
// idempotent no-op.
func TestWarmHibernateMigration000050(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000050_")); err != nil {
		t.Fatalf("migrate pre-000050: %v", err)
	}

	var userID, machineID, agentID, sessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('hib-owner', 'Hibernate Owner', 'hib-owner@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hib-box', 'machine', TRUE)
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'hib-agent', 'claude-code', 'example/repo')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode)
		VALUES ($1, 'hib01', 'claude-code', 'poll')
		RETURNING id
	`, agentID).Scan(&sessID); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000050: %v", err)
	}

	var (
		enabled    bool
		idleMin    int
		ctxMin     int
		fbRequests *int
		fbTokens   *int64
	)
	if err := pool.QueryRow(ctx, `
		SELECT warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min,
		       warm_hibernate_fallback_requests, warm_hibernate_fallback_tokens
		FROM users
		WHERE id = $1
	`, userID).Scan(&enabled, &idleMin, &ctxMin, &fbRequests, &fbTokens); err != nil {
		t.Fatalf("read upgraded user columns: %v", err)
	}
	if enabled || idleMin != 45 || ctxMin != 50000 || fbRequests != nil || fbTokens != nil {
		t.Fatalf("unexpected defaults: enabled=%v idle=%d ctx=%d fbReq=%v fbTok=%v",
			enabled, idleMin, ctxMin, fbRequests, fbTokens)
	}

	// CHECK constraints reject out-of-range idle_minutes and context_min.
	if _, err := pool.Exec(ctx, `UPDATE users SET warm_hibernate_idle_minutes = 5 WHERE id = $1`, userID); err == nil {
		t.Fatal("expected CHECK failure for warm_hibernate_idle_minutes < 10")
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET warm_hibernate_idle_minutes = 241 WHERE id = $1`, userID); err == nil {
		t.Fatal("expected CHECK failure for warm_hibernate_idle_minutes > 240")
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET warm_hibernate_context_min = 9999 WHERE id = $1`, userID); err == nil {
		t.Fatal("expected CHECK failure for warm_hibernate_context_min < 10000")
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET warm_hibernate_context_min = 500001 WHERE id = $1`, userID); err == nil {
		t.Fatal("expected CHECK failure for warm_hibernate_context_min > 500000")
	}

	// Valid update + hibernated handoff row with trigger_kind = 'hibernate'.
	if _, err := pool.Exec(ctx, `
		UPDATE users
		SET warm_hibernate_enabled = TRUE,
		    warm_hibernate_idle_minutes = 30,
		    warm_hibernate_context_min = 75000,
		    warm_hibernate_fallback_requests = 20,
		    warm_hibernate_fallback_tokens = 200000
		WHERE id = $1
	`, userID); err != nil {
		t.Fatalf("update valid warm_hibernate settings: %v", err)
	}

	var handoffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, handoff_note, trigger_kind, deposited_at
		) VALUES ($1, $2, 'hibernated', 'operator', 'hib-owner@agora', $3, 'Warm note.', 'hibernate', now())
		RETURNING id
	`, sessID, agentID, userID).Scan(&handoffID); err != nil {
		t.Fatalf("insert hibernated handoff: %v", err)
	}
	if handoffID <= 0 {
		t.Fatal("expected positive handoff id")
	}

	// Re-running 000050 must be an idempotent no-op that preserves operator changes.
	body, err := fs.ReadFile(migrations.FS, "000050_warm_hibernate.sql")
	if err != nil {
		t.Fatalf("read 000050: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000050: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		SELECT warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min,
		       warm_hibernate_fallback_requests, warm_hibernate_fallback_tokens
		FROM users
		WHERE id = $1
	`, userID).Scan(&enabled, &idleMin, &ctxMin, &fbRequests, &fbTokens); err != nil {
		t.Fatalf("read user columns after re-run: %v", err)
	}
	if !enabled || idleMin != 30 || ctxMin != 75000 || fbRequests == nil || *fbRequests != 20 || fbTokens == nil || *fbTokens != 200000 {
		t.Fatalf("settings overwritten on re-run: enabled=%v idle=%d ctx=%d fbReq=%v fbTok=%v",
			enabled, idleMin, ctxMin, fbRequests, fbTokens)
	}
}
