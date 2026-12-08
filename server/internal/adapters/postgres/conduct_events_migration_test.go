package postgres_test

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestConductEventsMigration000024(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000024_")); err != nil {
		t.Fatalf("migrate pre-000024: %v", err)
	}

	// Populate existing users, machines, agents, sessions before applying 000024.
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var userID, machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('admin0024', 'Admin', 'admin0024@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'box24', 'machine', FALSE, FALSE, $2) RETURNING id
	`, userID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'gemini', 'worker', 'agora', $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 's0024', 'gemini', 'poll', $2, $2) RETURNING id
	`, agentID, now).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000024: %v", err)
	}

	// Idempotent and single-transaction safe.
	body, err := fs.ReadFile(migrations.FS, "000024_conduct_events.sql")
	if err != nil {
		t.Fatalf("read 000024: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000024 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000024: %v", err)
	}

	// Verify ConductRepo round-trip, unique partial ref_event_id guard, and retention purge.
	repo := postgres.NewConductRepo(pool)
	threadID := int64(9999) // intentionally non-existent to confirm no thread FK
	status := 409

	if err := repo.RecordConductEvent(ctx, domain.ConductEventRecord{
		At:          now.Add(-2 * time.Hour),
		Rule:        domain.ConductRuleTooLong,
		Outcome:     domain.ConductOutcomeReminded,
		AgentID:     &agentID,
		SessionID:   &sessionID,
		ThreadID:    &threadID,
		OwnerUserID: &userID,
		Meta:        map[string]any{"char_len": 2100, "kind": "message"},
	}); err != nil {
		t.Fatalf("RecordConductEvent reminded: %v", err)
	}
	// Resolve twice: second call must be a no-op (unique partial index on ref_event_id).
	for i := 0; i < 2; i++ {
		if err := repo.ResolveLatestSessionReminder(
			ctx,
			sessionID,
			[]string{domain.ConductRuleTooLong},
			nil,
			now.Add(-24*time.Hour),
			domain.ConductEventRecord{
				At:          now.Add(-1 * time.Hour),
				AgentID:     &agentID,
				SessionID:   &sessionID,
				ThreadID:    &threadID,
				OwnerUserID: &userID,
			},
		); err != nil {
			t.Fatalf("ResolveLatestSessionReminder #%d: %v", i, err)
		}
	}
	if err := repo.RecordConductEvent(ctx, domain.ConductEventRecord{
		At:          now.Add(-30 * time.Minute),
		Rule:        "not_received",
		Outcome:     domain.ConductOutcomeBlocked,
		AgentID:     &agentID,
		SessionID:   &sessionID,
		ThreadID:    &threadID,
		OwnerUserID: &userID,
		HTTPStatus:  &status,
	}); err != nil {
		t.Fatalf("RecordConductEvent blocked: %v", err)
	}

	// Also seed an event older than 90 days + old write_refusal to verify PurgeOldRecords.
	oldTime := now.AddDate(0, 0, -100)
	if err := repo.RecordConductEvent(ctx, domain.ConductEventRecord{
		At:          oldTime,
		Rule:        domain.ConductRuleBurst,
		Outcome:     domain.ConductOutcomeReminded,
		AgentID:     &agentID,
		SessionID:   &sessionID,
		OwnerUserID: &userID,
	}); err != nil {
		t.Fatalf("RecordConductEvent old: %v", err)
	}
	ua := "agora-cli/test"
	if err := repo.RecordWriteRefusal(ctx, domain.WriteRefusalRecord{
		At:        oldTime,
		SessionID: &sessionID,
		AgentID:   &agentID,
		ThreadID:  &threadID,
		Status:    409,
		Code:      "not_received",
		UserAgent: &ua,
	}); err != nil {
		t.Fatalf("RecordWriteRefusal old: %v", err)
	}

	win7, err := repo.QueryConductWindow(ctx, 7, now.AddDate(0, 0, -7), 30)
	if err != nil {
		t.Fatalf("QueryConductWindow 7d: %v", err)
	}
	if win7.Totals.Reminded != 1 || win7.Totals.Followed != 1 || win7.Totals.Ignored != 0 || win7.Totals.Blocked != 1 {
		t.Fatalf("unexpected 7d totals: %+v", win7.Totals)
	}
	if len(win7.ByAgent) != 1 || win7.ByAgent[0].AgentHandle != "worker@box24" {
		t.Fatalf("unexpected 7d by_agent: %+v", win7.ByAgent)
	}

	workerRepo := postgres.NewWorkerRepo(pool)
	purged, err := workerRepo.PurgeOldRecords(ctx, now.AddDate(0, 0, -7), now.AddDate(0, 0, -90), 1000)
	if err != nil {
		t.Fatalf("PurgeOldRecords: %v", err)
	}
	if purged.ConductEvents != 1 || purged.WriteRefusals != 1 {
		t.Fatalf("expected 1 old conduct_event and 1 old write_refusal purged, got %+v", purged)
	}

	// Verify maxRowsPerTable cap also trims recent conduct_events and write_refusals.
	for i := 0; i < 2; i++ {
		if err := repo.RecordWriteRefusal(ctx, domain.WriteRefusalRecord{
			At:        now.Add(-time.Duration(i+1) * time.Minute),
			SessionID: &sessionID,
			AgentID:   &agentID,
			ThreadID:  &threadID,
			Status:    409,
			Code:      "not_received",
			UserAgent: &ua,
		}); err != nil {
			t.Fatalf("RecordWriteRefusal recent #%d: %v", i, err)
		}
	}
	capped, err := workerRepo.PurgeOldRecords(ctx, now.AddDate(0, 0, -7), now.AddDate(0, 0, -90), 1)
	if err != nil {
		t.Fatalf("PurgeOldRecords cap: %v", err)
	}
	if capped.ConductEvents < 2 || capped.WriteRefusals != 1 {
		t.Fatalf("expected cap purge to trim conduct_events (>=2) and write_refusals (1), got %+v", capped)
	}
}
