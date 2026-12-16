package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestHandoffNoteReminderMigration000056 seeds a handoff_note handoff before
// the upgrade, then checks that 000056 adds the three nullable reminder
// columns (defaulting to NULL on existing rows), that values written after
// the upgrade survive a forced idempotent rerun, and that the Solo ephemeral
// presence table gains last_busy_at.
func TestHandoffNoteReminderMigration000056(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000056_")); err != nil {
		t.Fatalf("migrate pre-000056: %v", err)
	}

	var userID, machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('hnr-owner', 'HNR Owner', 'hnr-owner@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator) VALUES ($1, 'hnr-box', 'machine', TRUE) RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, name, agent_type, repo) VALUES ($1, 'hnr-agent', 'claude-code', 'example/repo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode)
		VALUES ($1, 'hnr001', 'claude', 'push') RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	var preID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, requested_at, due_at, trigger_kind)
		VALUES ($1, $2, 'handoff_note', 'operator', 'hnr-operator', $3, $4, 'manual')
		RETURNING id
	`, sessionID, agentID, now, now.Add(5*time.Minute)).Scan(&preID); err != nil {
		t.Fatalf("seed pre-000056 handoff: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000056: %v", err)
	}

	checkColumns := func(handoffID int64, wantBC *int64, wantAcked, wantReminded *time.Time) {
		t.Helper()
		var bcID *int64
		var ackedAt, remindedAt *time.Time
		if err := pool.QueryRow(ctx, `
			SELECT note_signal_bc_id, note_signal_acked_at, note_reminded_at
			FROM handoffs WHERE id = $1
		`, handoffID).Scan(&bcID, &ackedAt, &remindedAt); err != nil {
			t.Fatalf("read handoff %d reminder columns: %v", handoffID, err)
		}
		if (bcID == nil) != (wantBC == nil) || (bcID != nil && wantBC != nil && *bcID != *wantBC) {
			t.Fatalf("handoff %d note_signal_bc_id = %v, want %v", handoffID, bcID, wantBC)
		}
		for name, pair := range map[string][2]*time.Time{
			"note_signal_acked_at": {ackedAt, wantAcked},
			"note_reminded_at":     {remindedAt, wantReminded},
		} {
			got, want := pair[0], pair[1]
			if (got == nil) != (want == nil) || (got != nil && want != nil && !got.Equal(*want)) {
				t.Fatalf("handoff %d %s = %v, want %v", handoffID, name, got, want)
			}
		}
	}
	// Existing rows gain NULL columns: no reminder can fire for them until a
	// signal breadcrumb id and acknowledgement are recorded.
	checkColumns(preID, nil, nil, nil)

	// Post-upgrade writes land in the new columns.
	var bcID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, kind, line, created_at)
		VALUES ($1, $2, 'signal', 'hnr signal', $3) RETURNING id
	`, agentID, sessionID, now).Scan(&bcID); err != nil {
		t.Fatalf("seed breadcrumb: %v", err)
	}
	ackedAt := now.Add(time.Second)
	remindedAt := now.Add(20 * time.Second)
	if _, err := pool.Exec(ctx, `
		UPDATE handoffs
		SET note_signal_bc_id = $2, note_signal_acked_at = $3, note_reminded_at = $4
		WHERE id = $1
	`, preID, bcID, ackedAt, remindedAt); err != nil {
		t.Fatalf("write reminder columns: %v", err)
	}
	checkColumns(preID, &bcID, &ackedAt, &remindedAt)

	// The Solo ephemeral presence table gains last_busy_at and keeps rows
	// written with it.
	var presenceExists bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM information_schema.tables
		    WHERE table_schema = 'public' AND table_name = 'ephemeral_session_presence'
		)
	`).Scan(&presenceExists); err != nil {
		t.Fatalf("check ephemeral table: %v", err)
	}
	if presenceExists {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ephemeral_session_presence (session_id, last_seen_at, in_turn, last_busy_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, sessionID, now, ackedAt, now.Add(15*time.Minute)); err != nil {
			t.Fatalf("insert presence with last_busy_at: %v", err)
		}
	}

	// Idempotent rerun: forget the applied version so the migrator executes
	// 000056 again. Written values must survive untouched.
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '000056_handoff_note_reminder.sql'`); err != nil {
		t.Fatalf("forget migration 000056: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("rerun 000056: %v", err)
	}
	checkColumns(preID, &bcID, &ackedAt, &remindedAt)
	if presenceExists {
		var lastBusyAt *time.Time
		if err := pool.QueryRow(ctx, `SELECT last_busy_at FROM ephemeral_session_presence WHERE session_id = $1`, sessionID).Scan(&lastBusyAt); err != nil {
			t.Fatalf("read last_busy_at after rerun: %v", err)
		}
		if lastBusyAt == nil || !lastBusyAt.Equal(ackedAt) {
			t.Fatalf("last_busy_at after rerun = %v, want %v", lastBusyAt, ackedAt)
		}
	}
}
