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

// TestDataMarksMigration000038 upgrades a database in use: no mark appears, and the
// migration can run twice. It then reads the marks back.
func TestDataMarksMigration000038(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000038_")); err != nil {
		t.Fatalf("migrate pre-000038: %v", err)
	}
	var userID, accountID, repoID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('marks-owner', 'Marks Owner', 'marks-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'cursor', 'Cursor', 'subscription', 'cursor:1') RETURNING id
	`, userID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'manual_only', 'confirmed', 'marks-owner')
	`, accountID); err != nil {
		t.Fatalf("seed choice: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name)
		VALUES ($1, 'example.test/client/site', 'site') RETURNING id
	`, userID).Scan(&repoID); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000038: %v", err)
	}
	// Migration 000041 closes the project, which is another matter.
	if _, err := pool.Exec(ctx, `UPDATE repositories SET no_supervised = FALSE`); err != nil {
		t.Fatalf("open the project: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000038_data_marks.sql")
	if err != nil {
		t.Fatalf("read 000038: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000038: %v", err)
	}

	repo := postgres.NewWorkerRepo(pool)
	accounts, err := repo.ListOwnerToolAccounts(ctx, userID)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("ListOwnerToolAccounts = (%v, %v), want one account", accounts, err)
	}
	if a := accounts[0]; !a.ManualOnly || a.ZDR != domain.ZDRMarkUnknown || a.Supervised {
		t.Fatalf("an account must keep its choices and get no mark, got %+v", a)
	}
	if index, err := repo.LoadMarkedProjects(ctx, userID); err != nil || index != nil {
		t.Fatalf("LoadMarkedProjects = (%v, %v), want no marked project", index, err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'zdr', 'excluded', 'marks-owner'), ($1, 'supervised', 'confirmed', 'marks-owner')
	`, accountID); err != nil {
		t.Fatalf("mark the account: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE repositories SET client_zdr = TRUE WHERE id = $1`, repoID); err != nil {
		t.Fatalf("mark the project: %v", err)
	}
	orch := postgres.NewOrchestrationRepo(pool)
	if accounts, err = orch.ListToolAccountsByOwner(ctx, userID); err != nil || len(accounts) != 1 ||
		accounts[0].ZDR != domain.ZDRMarkNo || !accounts[0].Supervised || !accounts[0].ManualOnly {
		t.Fatalf("ListToolAccountsByOwner = (%+v, %v), want the marks", accounts, err)
	}
	index, err := orch.LoadMarkedProjects(ctx, userID)
	if err != nil {
		t.Fatalf("LoadMarkedProjects: %v", err)
	}
	project, ok := index.Resolve(domain.SessionProjectInput{Remote: "https://example.test/client/site.git"})
	if !ok || !project.Marks().ClientZDR {
		t.Fatalf("project of the remote = (%+v, %v), want the client mark", project, ok)
	}
}
