package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestSuspensionSwitchesSessionsMigration000036 upgrades a database holding a
// suspension: it must not switch sessions, and the migration can run twice.
func TestSuspensionSwitchesSessionsMigration000036(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000036_")); err != nil {
		t.Fatalf("migrate pre-000036: %v", err)
	}
	var userID, accountID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('switch-owner', 'Switch Owner', 'switch-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'google', 'Google', 'subscription', 'google:1') RETURNING id
	`, userID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'suspended', 'confirmed', 'switch-owner')
	`, accountID); err != nil {
		t.Fatalf("seed suspension: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000036: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000036_suspension_switches_sessions.sql")
	if err != nil {
		t.Fatalf("read 000036: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000036: %v", err)
	}

	accounts, err := postgres.NewWorkerRepo(pool).ListOwnerToolAccounts(ctx, userID)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("ListOwnerToolAccounts = (%v, %v), want one account", accounts, err)
	}
	if !accounts[0].Suspended || accounts[0].SwitchesSessionsSince != nil {
		t.Fatalf("a suspension made before the rule must stay and switch nothing, got %+v", accounts[0])
	}
}
