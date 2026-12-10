package postgres_test

import (
	"context"
	"io/fs"
	"testing"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// Upgrade to the positions: nothing that was kept out of arbitration opens by itself, and
// a position chosen afterwards is not overwritten.
func TestAccountPositionUpgrade(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000040_")); err != nil {
		t.Fatalf("migrate pre-000040: %v", err)
	}
	owner := func(login string) (id int64) {
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email) VALUES ($1, $1, $1 || '@example.test') RETURNING id
		`, login).Scan(&id); err != nil {
			t.Fatalf("seed user: %v", err)
		}
		return id
	}
	account := func(user int64, provider string, manual bool) {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
			VALUES ($1, $2, $2, 'subscription', $2) RETURNING id
		`, user, provider).Scan(&id); err != nil {
			t.Fatalf("seed account: %v", err)
		}
		if manual {
			if _, err := pool.Exec(ctx, `
				INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
				VALUES ($1, 'manual_only', 'confirmed', 'owner')
			`, id); err != nil {
				t.Fatalf("seed choice: %v", err)
			}
		}
	}
	several, alone := owner("several"), owner("alone")
	account(several, "anthropic", false)
	account(several, "zai", true)
	account(several, "cursor", false)
	account(alone, "openai", false)
	account(alone, "mistral", true)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000040: %v", err)
	}
	repo := postgres.NewOrchestrationRepo(pool)
	check := func(user int64, want map[string]domain.AccountPosition) {
		t.Helper()
		accounts, err := repo.ListToolAccountsByOwner(ctx, user)
		if err != nil || len(accounts) != len(want) {
			t.Fatalf("accounts = (%+v, %v)", accounts, err)
		}
		for _, a := range accounts {
			if a.Position != want[a.Provider] {
				t.Errorf("%s = %q, want %q", a.Provider, a.Position, want[a.Provider])
			}
		}
	}
	check(several, map[string]domain.AccountPosition{"anthropic": "first", "zai": "named", "cursor": "named"})
	// An owner of backup providers only keeps them in arbitration.
	check(alone, map[string]domain.AccountPosition{"openai": "first", "mistral": "named"})

	if _, err := pool.Exec(ctx, `UPDATE tool_accounts SET position = 'after' WHERE owner_user_id = $1 AND provider = 'cursor'`, several); err != nil {
		t.Fatalf("choose a position: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000040_account_position.sql")
	if err != nil {
		t.Fatalf("read 000040: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000040: %v", err)
	}
	check(several, map[string]domain.AccountPosition{"anthropic": "first", "zai": "named", "cursor": "after"})

	// A second account of a provider follows the first one; an unknown position is refused.
	second, err := repo.UpsertToolAccount(ctx, domain.ToolAccount{OwnerUserID: several, Provider: "cursor", Label: "Other", Key: "cursor:2"})
	if err != nil || second.Position != domain.PositionAfter {
		t.Fatalf("second account = (%+v, %v), want position after", second, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tool_accounts SET position = 'last'`); err == nil {
		t.Fatal("an unknown position must be refused")
	}
}
