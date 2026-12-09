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

// TestToolAccountSuspensionMigration000029 upgrades a populated database: an existing
// manual_only choice survives, a 'suspended' choice becomes valid, an unknown kind
// is still refused, and the migration can run twice.
func TestToolAccountSuspensionMigration000029(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000029_")); err != nil {
		t.Fatalf("migrate pre-000029: %v", err)
	}

	var userID, accountID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('suspend-owner', 'Suspend Owner', 'suspend-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Max', 'subscription', 'anthropic:max') RETURNING id
	`, userID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'manual_only', 'confirmed', 'suspend-owner')
	`, accountID); err != nil {
		t.Fatalf("seed manual_only choice: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000029: %v", err)
	}

	var manual int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM tool_account_choices WHERE tool_account_id = $1 AND kind = 'manual_only'
	`, accountID).Scan(&manual); err != nil || manual != 1 {
		t.Fatalf("manual_only choice must survive the upgrade: n=%d err=%v", manual, err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'suspended', 'confirmed', 'suspend-owner')
	`, accountID); err != nil {
		t.Fatalf("suspended choice must be accepted: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'unknown_kind', 'confirmed', 'suspend-owner')
	`, accountID); err == nil {
		t.Fatal("an unknown choice kind must still be refused")
	}

	body, err := fs.ReadFile(migrations.FS, "000029_tool_account_suspension.sql")
	if err != nil {
		t.Fatalf("read 000029: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000029 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000029: %v", err)
	}
}
