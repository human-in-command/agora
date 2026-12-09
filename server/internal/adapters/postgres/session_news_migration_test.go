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

// TestSessionNewsMigration000030 upgrades a populated database: a session already
// open starts at 0, ClaimAgentNews then moves it forward once and never back,
// and the migration can run twice without resetting it.
func TestSessionNewsMigration000030(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000030_")); err != nil {
		t.Fatalf("migrate pre-000030: %v", err)
	}
	var sessionID int64
	if err := pool.QueryRow(ctx, `
		WITH u AS (
			INSERT INTO users (login, display_name, email)
			VALUES ('news-owner', 'News Owner', 'news-owner@example.test') RETURNING id
		), m AS (
			INSERT INTO machines (owner_user_id, name, kind)
			SELECT id, 'workstation', 'machine' FROM u RETURNING id
		), a AS (
			INSERT INTO agents (machine_id, agent_type, name, repo)
			SELECT id, 'claude-code', 'worker', 'demo' FROM m RETURNING id
		)
		INSERT INTO sessions (agent_id, code, adapter, wake_mode)
		SELECT id, 'news1', 'claude-code', 'push' FROM a RETURNING id
	`).Scan(&sessionID); err != nil {
		t.Fatalf("seed open session: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000030: %v", err)
	}

	repo := postgres.NewSessionRepo(pool)
	for _, step := range []struct {
		latest, through int
		claimed         bool
	}{
		{2, 0, true},
		{2, 0, false},
		{1, 0, false},
		{3, 2, true},
	} {
		through, claimed, err := repo.ClaimAgentNews(ctx, sessionID, step.latest)
		if err != nil || through != step.through || claimed != step.claimed {
			t.Fatalf("ClaimAgentNews(%d) = %d, %v, %v; want %d, %v", step.latest, through, claimed, err, step.through, step.claimed)
		}
	}

	body, err := fs.ReadFile(migrations.FS, "000030_session_news.sql")
	if err != nil {
		t.Fatalf("read 000030: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "--") && strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000030 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000030: %v", err)
	}
	var through int
	if err := pool.QueryRow(ctx, `SELECT news_through FROM sessions WHERE id = $1`, sessionID).Scan(&through); err != nil || through != 3 {
		t.Fatalf("news_through after re-run = %d, %v; want 3", through, err)
	}
}
