package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// Ending a sleeping session cancels its sleep before the session is closed: the
// hibernated handoff becomes abandoned with who asked and why, its note stays
// readable, and the close that follows leaves the threads. Only a row still
// hibernated moves, so a wake-up that claimed it first is never undone (#1000).
func TestAbandonHibernatedHandoffCancelsTheSleep(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var userID, machineID, agentID, sessID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner50', 'Owner', 'owner50@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box50', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, ended_at, end_reason)
		VALUES ($1, 'slp01', 'claude-code', 'poll', now(), 'detached')
		RETURNING id
	`, agentID).Scan(&sessID); err != nil {
		t.Fatalf("seed sleeping session: %v", err)
	}
	var handoffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, handoff_note, trigger_kind, deposited_at
		) VALUES ($1, $2, 'hibernated', 'operator', 'hib-owner@agora', $3, 'Warm note.', 'hibernate', now())
		RETURNING id
	`, sessID, agentID, userID).Scan(&handoffID); err != nil {
		t.Fatalf("seed hibernated handoff: %v", err)
	}

	repo := postgres.NewOrchestrationRepo(pool)

	exists, err := repo.HibernatedHandoffExists(ctx, sessID)
	if err != nil {
		t.Fatalf("HibernatedHandoffExists before: %v", err)
	}
	if !exists {
		t.Fatal("HibernatedHandoffExists = false on a session that sleeps, want true")
	}

	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	moved, err := repo.AbandonHibernatedHandoff(ctx, sessID, "sleep cancelled by operator", now)
	if err != nil {
		t.Fatalf("AbandonHibernatedHandoff: %v", err)
	}
	if !moved {
		t.Fatal("AbandonHibernatedHandoff = false on a sleeping session, want true")
	}

	var (
		state     string
		note      string
		reason    string
		seenAt    *time.Time
		abandoned *time.Time
		dueAt     *time.Time
	)
	if err := pool.QueryRow(ctx, `
		SELECT state, COALESCE(handoff_note, ''), COALESCE(reason, ''), seen_at, abandoned_at, due_at
		FROM handoffs WHERE id = $1
	`, handoffID).Scan(&state, &note, &reason, &seenAt, &abandoned, &dueAt); err != nil {
		t.Fatalf("read handoff: %v", err)
	}
	if state != "abandoned" {
		t.Fatalf("handoff state = %q, want abandoned", state)
	}
	if note != "Warm note." {
		t.Fatalf("handoff note = %q, want the note to stay readable", note)
	}
	if reason != "sleep cancelled by operator" {
		t.Fatalf("handoff reason = %q, want the reason given", reason)
	}
	if seenAt == nil || !seenAt.UTC().Equal(now) {
		t.Fatalf("handoff seen_at = %v, want %v so nothing is reported as left in place", seenAt, now)
	}
	if abandoned == nil || !abandoned.UTC().Equal(now) {
		t.Fatalf("handoff abandoned_at = %v, want %v", abandoned, now)
	}
	if dueAt != nil {
		t.Fatalf("handoff due_at = %v, want cleared", dueAt)
	}

	exists, err = repo.HibernatedHandoffExists(ctx, sessID)
	if err != nil {
		t.Fatalf("HibernatedHandoffExists after: %v", err)
	}
	if exists {
		t.Fatal("HibernatedHandoffExists = true after the sleep was cancelled, want false")
	}

	// A wake-up that claimed the row, or a second end, moves nothing: the gesture
	// must not claim a success it did not get.
	moved, err = repo.AbandonHibernatedHandoff(ctx, sessID, "again", now)
	if err != nil {
		t.Fatalf("AbandonHibernatedHandoff (second time): %v", err)
	}
	if moved {
		t.Fatal("AbandonHibernatedHandoff = true with no sleep left, want false")
	}
}
