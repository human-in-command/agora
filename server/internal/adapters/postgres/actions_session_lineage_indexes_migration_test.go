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

func TestActionsSessionLineageIndexesMigration000028(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000028_")); err != nil {
		t.Fatalf("migrate pre-000028: %v", err)
	}
	// Rows that exist before the upgrade, including a result that is not a session id.
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (login, display_name, email, state) VALUES ('lin', 'Lin', 'lin@example.test', 'active')
	`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	var machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at)
		SELECT 'lin-box', id, 'machine', FALSE, FALSE, now() FROM users WHERE login = 'lin' RETURNING id
	`).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'lin-agent', 'claude', 'repo', now(), now()) RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'bbbbc', 'acp', 'poll', now(), now()) RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	for _, result := range []string{`{"session_id": 12}`, `{"session_id": "not-a-number"}`, `{}`} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_session_id, requester_handle, depth, state, result)
			VALUES ('launch', $1, 'agent', $1, 'a@m', 1, 'done', $2::jsonb)
		`, sessionID, result); err != nil {
			t.Fatalf("seed action %s: %v", result, err)
		}
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000028: %v", err)
	}

	for _, idx := range []string{"ix_actions_target_session_lineage", "ix_actions_result_session_lineage"} {
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM pg_indexes WHERE tablename = 'actions' AND indexname = $1
		`, idx).Scan(&n); err != nil || n != 1 {
			t.Fatalf("expected %s, got n=%d err=%v", idx, n, err)
		}
	}

	body, err := fs.ReadFile(migrations.FS, "000028_actions_session_lineage_indexes.sql")
	if err != nil {
		t.Fatalf("read 000028: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000028 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000028: %v", err)
	}
}
