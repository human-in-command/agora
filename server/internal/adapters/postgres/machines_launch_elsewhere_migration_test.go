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

// TestMachinesLaunchElsewhereMigration000042 upgrades a database in use: each owner's
// oldest active machine may launch on the others, a machine added later may not, and what
// the owner decides next survives a second run.
func TestMachinesLaunchElsewhereMigration000042(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000042_")); err != nil {
		t.Fatalf("migrate pre-000042: %v", err)
	}
	var first, second int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('scope-a', 'A', 'scope-a@example.test') RETURNING id
	`).Scan(&first); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('scope-b', 'B', 'scope-b@example.test') RETURNING id
	`).Scan(&second); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at, retired_at) VALUES
		($1, 'retired', 'machine', FALSE, FALSE, '2026-01-01', '2026-02-01'),
		($1, 'console', 'machine', TRUE, FALSE, '2026-01-02', NULL),
		($1, 'agora', 'application', FALSE, TRUE, '2026-01-03', NULL),
		($1, 'oldest', 'machine', FALSE, FALSE, '2026-01-04', NULL),
		($1, 'newer', 'machine', FALSE, FALSE, '2026-01-05', NULL),
		($2, 'only', 'machine', FALSE, FALSE, '2026-01-06', NULL),
		($2, 'twin', 'machine', FALSE, FALSE, '2026-01-06', NULL)
	`, first, second); err != nil {
		t.Fatalf("seed machines: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000042: %v", err)
	}
	marked := func() string {
		t.Helper()
		var names string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(name, ',' ORDER BY name), '') FROM machines WHERE launches_elsewhere`).Scan(&names); err != nil {
			t.Fatalf("read the setting: %v", err)
		}
		return names
	}
	if got := marked(); got != "oldest,only" {
		t.Fatalf("set on %q, want each owner's oldest active machine", got)
	}

	if _, err := pool.Exec(ctx, `UPDATE machines SET launches_elsewhere = (name = 'newer')`); err != nil {
		t.Fatalf("owner decides: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000042_machines_launch_elsewhere.sql")
	if err != nil {
		t.Fatalf("read 000042: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000042: %v", err)
	}
	if got := marked(); got != "newer" {
		t.Fatalf("after a second run, set on %q, want newer", got)
	}

	// A new machine: the first of its owner may launch elsewhere, the next ones may not.
	repo := postgres.NewMachineRepo(pool)
	if m, err := repo.CreateMachine(ctx, domain.Machine{OwnerUserID: first, Name: "added"}); err != nil || m.LaunchesElsewhere {
		t.Fatalf("a machine added to others = (%+v, %v), want it closed", m, err)
	}
	var third int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('scope-c', 'C', 'scope-c@example.test') RETURNING id
	`).Scan(&third); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if m, err := repo.CreateMachine(ctx, domain.Machine{OwnerUserID: third, Name: "agora", Kind: "application", IsInterface: true}); err != nil || m.LaunchesElsewhere {
		t.Fatalf("an interface entry = (%+v, %v), want it closed", m, err)
	}
	if m, err := repo.CreateMachine(ctx, domain.Machine{OwnerUserID: third, Name: "first"}); err != nil || !m.LaunchesElsewhere {
		t.Fatalf("the first machine = (%+v, %v), want it open", m, err)
	}
}
