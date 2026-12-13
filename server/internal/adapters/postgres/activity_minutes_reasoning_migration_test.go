package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// TestActivityMinutesReasoningMigration000048 upgrades a populated database to
// add activity_minutes.reasoning (nullable, CHECK length 1..40), verifies
// pre-existing rows remain NULL, verifies writing reasoning via both single
// and batch upserts, and verifies re-running the migration is idempotent.
func TestActivityMinutesReasoningMigration000048(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000048_")); err != nil {
		t.Fatalf("migrate pre-000048: %v", err)
	}

	var userID, machID, agentID, sessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('usage-reas-owner', 'Usage Reasoning Owner', 'usage-reas@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind)
		VALUES ($1, 'box-reas', 'machine')
		RETURNING id
	`, userID).Scan(&machID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'worker-reas', 'claude-code', 'perso/agora')
		RETURNING id
	`, machID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, model, reasoning)
		VALUES ($1, 'r437a', 'claude-code', 'push', 'claude-opus-4-6', 'high')
		RETURNING id
	`, agentID).Scan(&sessID); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	mOld := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		INSERT INTO activity_minutes (
			session_id, minute, working_seconds,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, requests
		)
		VALUES ($1, $2, 30, 1000, 200, 5000, 100, 2)
	`, sessID, mOld); err != nil {
		t.Fatalf("seed pre-000048 activity_minutes: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000048: %v", err)
	}

	var oldReasoning *string
	if err := pool.QueryRow(ctx, `
		SELECT reasoning FROM activity_minutes WHERE session_id = $1 AND minute = $2
	`, sessID, mOld).Scan(&oldReasoning); err != nil {
		t.Fatalf("read legacy activity_minutes row: %v", err)
	}
	if oldReasoning != nil {
		t.Fatalf("legacy row reasoning = %q, want NULL", *oldReasoning)
	}

	repo := postgres.NewOrchestrationRepo(pool)
	mMed := mOld.Add(time.Minute)
	mHigh := mOld.Add(2 * time.Minute)
	if err := repo.UpsertActivityMinute(ctx, domain.ActivityMinuteRecord{
		SessionID:    sessID,
		Minute:       mMed,
		InputTokens:  500,
		OutputTokens: 100,
		Requests:     1,
		Reasoning:    "medium",
	}); err != nil {
		t.Fatalf("UpsertActivityMinute: %v", err)
	}
	if err := repo.UpsertActivityMinutesBatch(ctx, []domain.ActivityMinuteRecord{
		{
			SessionID:    sessID,
			Minute:       mHigh,
			InputTokens:  800,
			OutputTokens: 200,
			Requests:     2,
			Reasoning:    "high",
		},
	}); err != nil {
		t.Fatalf("UpsertActivityMinutesBatch: %v", err)
	}

	// Re-run 000048 directly to verify idempotence preserves stored values.
	body, err := fs.ReadFile(migrations.FS, "000048_activity_minutes_reasoning.sql")
	if err != nil {
		t.Fatalf("read 000048: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000048: %v", err)
	}

	var gotMed, gotHigh *string
	if err := pool.QueryRow(ctx, `SELECT reasoning FROM activity_minutes WHERE session_id = $1 AND minute = $2`, sessID, mMed).Scan(&gotMed); err != nil {
		t.Fatalf("read medium row after rerun: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT reasoning FROM activity_minutes WHERE session_id = $1 AND minute = $2`, sessID, mHigh).Scan(&gotHigh); err != nil {
		t.Fatalf("read high row after rerun: %v", err)
	}
	if gotMed == nil || *gotMed != "medium" {
		t.Fatalf("medium row reasoning = %v, want 'medium'", gotMed)
	}
	if gotHigh == nil || *gotHigh != "high" {
		t.Fatalf("high row reasoning = %v, want 'high'", gotHigh)
	}
}
