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

// TestCommandUsageMigration000033 upgrades a populated database, runs the
// migration twice, and checks the totals and the 90-day purge.
func TestCommandUsageMigration000033(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000033_")); err != nil {
		t.Fatalf("migrate pre-000033: %v", err)
	}
	var userID, machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('owner33', 'Owner', 'owner33@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box33', 'machine') RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'agora') RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 's0033', 'gemini', 'poll', now(), now()) RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000033: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000033_command_usage.sql")
	if err != nil {
		t.Fatalf("read 000033: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000033: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if !strings.HasPrefix(line, "--") && strings.Contains(strings.ToUpper(line), "CONCURRENTLY") {
			t.Fatalf("000033 must stay single-transaction safe: %s", line)
		}
	}

	repo := postgres.NewCommandUsageRepo(pool)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	total := domain.CommandUsageTotal{SessionID: sessionID, Command: "read", Outcome: "ok", LeMS: 100, Uses: 2}
	for _, at := range []struct {
		machine int64
		day     time.Time
	}{{machineID, now}, {machineID, now}, {machineID + 1, now}, {machineID, now.AddDate(0, 0, -100)}} {
		if err := repo.AddCommandUsage(ctx, at.machine, at.day, []domain.CommandUsageTotal{total}); err != nil {
			t.Fatalf("AddCommandUsage: %v", err)
		}
	}
	w, err := repo.QueryCommandUsage(ctx, 7, domain.CommandUsageSince(now, 7))
	if err != nil {
		t.Fatalf("QueryCommandUsage: %v", err)
	}
	// 2 + 2 for the agent, 2 from a machine that does not own the session.
	if w.Totals.Uses != 6 || len(w.ByAgent) != 1 || w.ByAgent[0].Uses != 4 || w.ByAgent[0].AgentHandle != "worker@box33" {
		t.Fatalf("window %+v", w)
	}
	purged, err := postgres.NewWorkerRepo(pool).PurgeOldRecords(ctx, now.AddDate(0, 0, -7), now.AddDate(0, 0, -90), 1000)
	if err != nil || purged.CommandUsage != 1 {
		t.Fatalf("purge %+v err=%v", purged, err)
	}
}
