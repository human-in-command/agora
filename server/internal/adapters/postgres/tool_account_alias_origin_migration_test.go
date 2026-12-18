package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestToolAccountAliasOriginMigration000062 upgrades a database holding an
// alias: it becomes a user alias, the origin list is closed, and re-running the
// migration keeps the data.
func TestToolAccountAliasOriginMigration000062(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000062_")); err != nil {
		t.Fatalf("migrate pre-000062: %v", err)
	}
	var userID, accountID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('alias-owner', 'Alias Owner', 'alias-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'openai', 'OpenAI', 'subscription', 'openai:account:real') RETURNING id
	`, userID).Scan(&accountID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_aliases (owner_user_id, key, tool_account_id, machine, set_by_user)
		VALUES ($1, 'openai:default', $2, 'ui', 'operator')
	`, userID, accountID); err != nil {
		t.Fatalf("seed alias: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000062: %v", err)
	}
	var origin string
	if err := pool.QueryRow(ctx, `SELECT origin FROM tool_account_aliases WHERE owner_user_id = $1`, userID).Scan(&origin); err != nil || origin != "user" {
		t.Fatalf("existing alias origin = (%q, %v), want user", origin, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tool_account_aliases SET origin = 'auto' WHERE owner_user_id = $1`, userID); err != nil {
		t.Fatalf("set auto origin: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tool_account_aliases SET origin = 'other' WHERE owner_user_id = $1`, userID); err == nil {
		t.Fatal("an origin outside the closed list must be refused")
	}
	body, err := fs.ReadFile(migrations.FS, "000062_tool_account_alias_origin.sql")
	if err != nil {
		t.Fatalf("read 000062: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000062: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT origin FROM tool_account_aliases WHERE owner_user_id = $1`, userID).Scan(&origin); err != nil || origin != "auto" {
		t.Fatalf("origin after idempotent re-run = (%q, %v), want auto", origin, err)
	}
}
