package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"odea/server/db/migrations"
	"odea/server/internal/adapters/postgres"
	"odea/shared/apiv3"
)

// TestSessionEndReasonsMigration000065 upgrades a populated database from
// pre-000065, re-runs 000065 for idempotency, and checks that existing session
// rows stay untouched, in-flight terminate actions get their end_reason,
// finished actions stay untouched, and the widened CHECK accepts all 9 codes
// while rejecting unknown values.
func TestSessionEndReasonsMigration000065(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000065_")); err != nil {
		t.Fatalf("migrate pre-000065: %v", err)
	}

	var userID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner65', 'Owner', 'owner65@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box65', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	var openID, detachedID, expiredID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'op065', 'gemini', 'poll', now(), now()) RETURNING id
	`, agentID).Scan(&openID); err != nil {
		t.Fatalf("seed open session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'dt065', 'gemini', 'poll', now(), now(), now(), 'detached') RETURNING id
	`, agentID).Scan(&detachedID); err != nil {
		t.Fatalf("seed detached session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'ex065', 'gemini', 'poll', now(), now(), now(), 'expired') RETURNING id
	`, agentID).Scan(&expiredID); err != nil {
		t.Fatalf("seed expired session: %v", err)
	}

	var handoffActID, stopActID, doneActID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters)
		VALUES ('odea/session.terminate', $1, 'operator', 'Odea', 1, 'requested', '{"handoff_id": 42}'::jsonb)
		RETURNING id
	`, openID).Scan(&handoffActID); err != nil {
		t.Fatalf("seed handoff terminate action: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters)
		VALUES ('odea/session.terminate', $1, 'human', 'owner65', 1, 'in_progress', '{"reason": "operator stop"}'::jsonb)
		RETURNING id
	`, openID).Scan(&stopActID); err != nil {
		t.Fatalf("seed stop terminate action: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, finished_at)
		VALUES ('odea/session.terminate', $1, 'human', 'owner65', 1, 'done', '{"reason": "finished"}'::jsonb, now())
		RETURNING id
	`, openID).Scan(&doneActID); err != nil {
		t.Fatalf("seed finished terminate action: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000065: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000065_session_end_reasons.sql")
	if err != nil {
		t.Fatalf("read 000065: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000065: %v", err)
	}

	var openReason, detachedReason, expiredReason *string
	if err := pool.QueryRow(ctx, `SELECT end_reason FROM sessions WHERE id = $1`, openID).Scan(&openReason); err != nil || openReason != nil {
		t.Fatalf("open session end_reason = %v, err=%v, want nil", openReason, err)
	}
	if err := pool.QueryRow(ctx, `SELECT end_reason FROM sessions WHERE id = $1`, detachedID).Scan(&detachedReason); err != nil || detachedReason == nil || *detachedReason != "detached" {
		t.Fatalf("detached session end_reason = %v, err=%v, want detached", detachedReason, err)
	}
	if err := pool.QueryRow(ctx, `SELECT end_reason FROM sessions WHERE id = $1`, expiredID).Scan(&expiredReason); err != nil || expiredReason == nil || *expiredReason != "expired" {
		t.Fatalf("expired session end_reason = %v, err=%v, want expired", expiredReason, err)
	}

	var handoffReason, stopReason, doneReason *string
	if err := pool.QueryRow(ctx, `SELECT parameters->>'end_reason' FROM actions WHERE id = $1`, handoffActID).Scan(&handoffReason); err != nil || handoffReason == nil || *handoffReason != "handoff" {
		t.Fatalf("handoff action end_reason = %v, err=%v, want handoff", handoffReason, err)
	}
	if err := pool.QueryRow(ctx, `SELECT parameters->>'end_reason' FROM actions WHERE id = $1`, stopActID).Scan(&stopReason); err != nil || stopReason == nil || *stopReason != "stop_requested" {
		t.Fatalf("stop action end_reason = %v, err=%v, want stop_requested", stopReason, err)
	}
	if err := pool.QueryRow(ctx, `SELECT parameters->>'end_reason' FROM actions WHERE id = $1`, doneActID).Scan(&doneReason); err != nil || doneReason != nil {
		t.Fatalf("finished action end_reason = %v, err=%v, want nil", doneReason, err)
	}

	for i, reason := range apiv3.AllSessionEndReasons() {
		if _, err := pool.Exec(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
			VALUES ($1, $2, 'gemini', 'poll', now(), now(), now(), $3)
		`, agentID, string([]byte{'c', 'k', '0', '0', byte('a' + i)}), string(reason)); err != nil {
			t.Fatalf("CHECK must accept %q: %v", reason, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'bad65', 'gemini', 'poll', now(), now(), now(), 'banana')
	`, agentID); err == nil {
		t.Fatal("CHECK must reject end_reason 'banana'")
	}
}
