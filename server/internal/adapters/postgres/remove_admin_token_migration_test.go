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

// TestRemoveAdminTokenMigration000031 upgrades a populated database: the tokens of an
// administration entry are revoked and the entry retired, nothing is deleted, and nothing
// else is touched. A second run changes nothing.
func TestRemoveAdminTokenMigration000031(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000031_")); err != nil {
		t.Fatalf("migrate pre-000031: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		WITH u AS (
			INSERT INTO users (login, display_name, email)
			VALUES ('token-owner', 'Token Owner', 'token-owner@example.test') RETURNING id
		)
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, retired_at)
		SELECT u.id, v.name, v.kind, v.op, v.iface, v.retired::timestamptz
		FROM u, (VALUES
			('admin-entry', 'machine', TRUE, FALSE, NULL),
			('admin-retired', 'machine', TRUE, FALSE, '2026-11-01T00:00:00Z'),
			('admin-with-agents', 'machine', TRUE, FALSE, NULL),
			('agora', 'application', TRUE, TRUE, NULL),
			('workstation', 'machine', FALSE, FALSE, NULL)
		) AS v(name, kind, op, iface, retired);
	`); err != nil {
		t.Fatalf("seed machines: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		SELECT id, 'claude-code', 'worker', 'demo' FROM machines WHERE name IN ('admin-with-agents', 'agora', 'workstation')
	`); err != nil {
		t.Fatalf("seed agents: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_via, uses_count)
		SELECT id, md5(name), CASE WHEN is_operator THEN 'bootstrap' ELSE 'enrollment' END, 7 FROM machines
	`); err != nil {
		t.Fatalf("seed active tokens: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_via, revoked_at, revoked_by, revoked_reason)
		SELECT id, 'old', 'bootstrap', '2026-10-01T00:00:00Z', 'owner', 'replaced' FROM machines WHERE name = 'admin-entry'
	`); err != nil {
		t.Fatalf("seed revoked token: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000031: %v", err)
	}

	// The whole state, dates included: the second run must leave it identical.
	state := func() string {
		t.Helper()
		var out string
		if err := pool.QueryRow(ctx, `
			SELECT string_agg(concat_ws(' ', m.name, m.is_operator, m.retired_at, t.token_hash, t.revoked_at, t.revoked_by, t.revoked_reason, t.uses_count), E'\n' ORDER BY t.id)
			FROM machines m JOIN machine_tokens t ON t.machine_id = m.id
		`).Scan(&out); err != nil {
			t.Fatalf("read state: %v", err)
		}
		return out
	}
	for name, want := range map[string]struct{ operator, retired, active bool }{
		"admin-entry":       {true, true, false},
		"admin-retired":     {true, true, false},
		"admin-with-agents": {true, false, false},
		"agora":             {true, false, false},
		"workstation":       {false, false, true},
	} {
		var operator, retired, active bool
		if err := pool.QueryRow(ctx, `
			SELECT m.is_operator, m.retired_at IS NOT NULL,
			       EXISTS (SELECT 1 FROM machine_tokens t WHERE t.machine_id = m.id AND t.revoked_at IS NULL)
			FROM machines m WHERE m.name = $1
		`, name).Scan(&operator, &retired, &active); err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if operator != want.operator || retired != want.retired || active != want.active {
			t.Errorf("%s: operator=%v retired=%v active token=%v, want %+v", name, operator, retired, active, want)
		}
	}
	var old string
	if err := pool.QueryRow(ctx, `SELECT revoked_by || ' ' || revoked_reason FROM machine_tokens WHERE token_hash = 'old'`).Scan(&old); err != nil || old != "owner replaced" {
		t.Errorf("an earlier revocation was rewritten: %q, %v", old, err)
	}
	var kept string
	if err := pool.QueryRow(ctx, `SELECT retired_at::date::text FROM machines WHERE name = 'admin-retired'`).Scan(&kept); err != nil || !strings.HasPrefix(kept, "2026-1") {
		t.Errorf("an earlier removal was rewritten: %q, %v", kept, err)
	}

	before := state()
	body, err := fs.ReadFile(migrations.FS, "000031_remove_admin_token.sql")
	if err != nil {
		t.Fatalf("read 000031: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000031: %v", err)
	}
	if after := state(); after != before {
		t.Errorf("the second run changed the state:\n%s\nwant:\n%s", after, before)
	}
}
