package postgres_test

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

func TestThreadGoalReviewMigration000023(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000023_")); err != nil {
		t.Fatalf("migrate pre-000023: %v", err)
	}

	tCreated := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	tGoal1 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	tGoal2 := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)

	var userID, machineID, creatorAgentID, reviewerAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('operator', 'Operator', 'operator@example.test', TRUE, $1) RETURNING id
	`, tCreated).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'devbox', 'machine', FALSE, FALSE, $2) RETURNING id
	`, userID, tCreated).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', 'opener', 'agora', $2, $2) RETURNING id
	`, machineID, tCreated).Scan(&creatorAgentID); err != nil {
		t.Fatalf("seed creator agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'gemini', 'reviewer', 'agora', $2, $2) RETURNING id
	`, machineID, tCreated).Scan(&reviewerAgentID); err != nil {
		t.Fatalf("seed reviewer agent: %v", err)
	}

	// 1. Thread opened with a goal and no 'goal' system event (Go-era opening).
	var thNoEvent int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, goal, created_by, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('Opened with goal', 'Ship release cleanly', $1, $2, 'open', $2, 'personal', $3) RETURNING id
	`, creatorAgentID, tCreated, userID).Scan(&thNoEvent); err != nil {
		t.Fatalf("seed thNoEvent: %v", err)
	}

	// 2. Thread with two 'goal' system events: latest event must win.
	var thWithEvents int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, goal, created_by, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('Updated goal thread', 'Refined durable scope', $1, $2, 'open', $3, 'personal', $4) RETURNING id
	`, creatorAgentID, tCreated, tGoal2, userID).Scan(&thWithEvents); err != nil {
		t.Fatalf("seed thWithEvents: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, 'system', 'Thread goal set: Initial scope', 'goal', '{"goal":"Initial scope","qui":"opener@devbox"}'::jsonb, $3)
	`, thWithEvents, userID, tGoal1); err != nil {
		t.Fatalf("seed goal event 1: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, 'system', $3, 'Thread goal set: Refined durable scope', 'goal', '{"goal":"Refined durable scope"}'::jsonb, $4)
	`, thWithEvents, userID, reviewerAgentID, tGoal2); err != nil {
		t.Fatalf("seed goal event 2: %v", err)
	}

	// 3. Thread with no goal at all: review fields stay NULL.
	var thNoGoal int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('No goal thread', $1, $2, 'open', $2, 'personal', $3) RETURNING id
	`, creatorAgentID, tCreated, userID).Scan(&thNoGoal); err != nil {
		t.Fatalf("seed thNoGoal: %v", err)
	}

	check := func(label string) {
		t.Helper()
		var (
			at1, at2, at3 *time.Time
			by1, by2, by3 *string
		)
		if err := pool.QueryRow(ctx, `SELECT goal_reviewed_at, goal_reviewed_by FROM threads WHERE id = $1`, thNoEvent).Scan(&at1, &by1); err != nil {
			t.Fatalf("%s: read thNoEvent: %v", label, err)
		}
		if at1 == nil || !at1.UTC().Equal(tCreated) {
			t.Fatalf("%s: thNoEvent goal_reviewed_at = %v, want %v", label, at1, tCreated)
		}
		if by1 == nil || *by1 != "opener@devbox" {
			t.Fatalf("%s: thNoEvent goal_reviewed_by = %v, want opener@devbox", label, by1)
		}

		if err := pool.QueryRow(ctx, `SELECT goal_reviewed_at, goal_reviewed_by FROM threads WHERE id = $1`, thWithEvents).Scan(&at2, &by2); err != nil {
			t.Fatalf("%s: read thWithEvents: %v", label, err)
		}
		if at2 == nil || !at2.UTC().Equal(tGoal2) {
			t.Fatalf("%s: thWithEvents goal_reviewed_at = %v, want %v", label, at2, tGoal2)
		}
		if by2 == nil || *by2 != "reviewer@devbox" {
			t.Fatalf("%s: thWithEvents goal_reviewed_by = %v, want reviewer@devbox", label, by2)
		}

		if err := pool.QueryRow(ctx, `SELECT goal_reviewed_at, goal_reviewed_by FROM threads WHERE id = $1`, thNoGoal).Scan(&at3, &by3); err != nil {
			t.Fatalf("%s: read thNoGoal: %v", label, err)
		}
		if at3 != nil || by3 != nil {
			t.Fatalf("%s: thNoGoal expected NULL review fields, got (%v, %v)", label, at3, by3)
		}
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000023: %v", err)
	}
	check("after 000023")

	// Idempotent and single-transaction safe.
	body, err := fs.ReadFile(migrations.FS, "000023_thread_goal_review.sql")
	if err != nil {
		t.Fatalf("read 000023: %v", err)
	}
	if strings.Contains(strings.ToUpper(string(body)), "CONCURRENTLY") {
		t.Fatal("000023 must stay single-transaction safe")
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000023: %v", err)
	}
	check("after re-run")
}
