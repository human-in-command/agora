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

// TestNoSupervisedMigration000039 upgrades a database in use: the projects that are only
// personal start closed to supervised subscriptions, and what the owner decides next
// survives a second run.
func TestNoSupervisedMigration000039(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000039_")); err != nil {
		t.Fatalf("migrate pre-000039: %v", err)
	}
	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('closed-owner', 'Owner', 'closed-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, context_tags) VALUES
		($1, 'example.test/a/home', 'home', '{personal}'),
		($1, 'example.test/a/work', 'work', '{work}'),
		($1, 'example.test/a/both', 'both', '{personal,work}'),
		($1, 'example.test/a/none', 'none', '{}')
	`, userID); err != nil {
		t.Fatalf("seed projects: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000040_")); err != nil {
		t.Fatalf("migrate 000039: %v", err)
	}
	on := func() string {
		t.Helper()
		var names string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(display_name, ',' ORDER BY display_name), '') FROM repositories WHERE no_supervised`).Scan(&names); err != nil {
			t.Fatalf("read the setting: %v", err)
		}
		return names
	}
	if got := on(); got != "home" {
		t.Fatalf("set on %q, want home only", got)
	}
	index, err := postgres.NewOrchestrationRepo(pool).LoadMarkedProjects(ctx, userID)
	if err != nil {
		t.Fatalf("LoadMarkedProjects: %v", err)
	}
	project, ok := index.Resolve(domain.SessionProjectInput{Remote: "https://example.test/a/home.git"})
	if !ok || !project.Marks().NoSupervised {
		t.Fatalf("project of the remote = (%+v, %v), want the setting", project, ok)
	}

	if _, err := pool.Exec(ctx, `UPDATE repositories SET no_supervised = (display_name = 'work')`); err != nil {
		t.Fatalf("owner decides: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000039_no_supervised.sql")
	if err != nil {
		t.Fatalf("read 000039: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000039: %v", err)
	}
	if got := on(); got != "work" {
		t.Fatalf("after a second run, set on %q, want work only", got)
	}
}

// TestProjectsStartUnsupervisedMigration000041 upgrades a database in use: every project
// not tagged as work only is closed to supervised subscriptions, and so is a new one; what
// the owner decides next survives a second run.
func TestProjectsStartUnsupervisedMigration000041(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000041_")); err != nil {
		t.Fatalf("migrate pre-000041: %v", err)
	}
	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('start-owner', 'Owner', 'start-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, context_tags) VALUES
		($1, 'example.test/b/home', 'home', '{personal}'),
		($1, 'example.test/b/work', 'work', '{work}'),
		($1, 'example.test/b/both', 'both', '{personal,work}'),
		($1, 'example.test/b/none', 'none', '{}')
	`, userID); err != nil {
		t.Fatalf("seed projects: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000041: %v", err)
	}
	closed := func() string {
		t.Helper()
		var names string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(display_name, ',' ORDER BY display_name), '') FROM repositories WHERE no_supervised`).Scan(&names); err != nil {
			t.Fatalf("read the setting: %v", err)
		}
		return names
	}
	if got := closed(); got != "both,home,none" {
		t.Fatalf("closed = %q, want all but work", got)
	}

	if _, err := pool.Exec(ctx, `UPDATE repositories SET no_supervised = FALSE WHERE display_name = 'none'`); err != nil {
		t.Fatalf("owner decides: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, context_tags) VALUES ($1, 'example.test/b/new', 'new', '{work}')
	`, userID); err != nil {
		t.Fatalf("create a project: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000041_projects_start_unsupervised.sql")
	if err != nil {
		t.Fatalf("read 000041: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000041: %v", err)
	}
	if got := closed(); got != "both,home,new" {
		t.Fatalf("after a second run, closed = %q, want both,home,new", got)
	}
}
