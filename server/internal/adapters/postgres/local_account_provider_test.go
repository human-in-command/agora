package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// TestLocalAccountProviderNormalizedAtUpsert proves the two writers of a
// tool_accounts row — the installations declaration (provider = the
// endpoint's id) and the connector's accounts push (provider = "local") —
// converge on one row with provider "local", in both orders, and that an
// existing row left with the endpoint's id self-fixes at the next
// declaration. Other account types keep their provider (#980).
func TestLocalAccountProviderNormalizedAtUpsert(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('local-owner', 'Local Owner', 'local-owner@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	orch := postgres.NewOrchestrationRepo(pool)
	localAcc := func(provider, key string) domain.ToolAccount {
		return domain.ToolAccount{
			OwnerUserID: userID,
			Provider:    provider,
			Label:       "Local Server",
			Type:        domain.AccountTypeLocal,
			BillingTier: domain.BillingTierLocal,
			Key:         key,
		}
	}
	readProvider := func(key string) string {
		var provider string
		if err := pool.QueryRow(ctx, `SELECT provider FROM tool_accounts WHERE key = $1`, key).Scan(&provider); err != nil {
			t.Fatalf("read account %q: %v", key, err)
		}
		return provider
	}

	// Key 1: installations declaration first (endpoint id), connector push second.
	if _, err := orch.UpsertToolAccount(ctx, localAcc("ep0", "local:ep0:aaa")); err != nil {
		t.Fatalf("upsert declaration: %v", err)
	}
	if _, err := orch.UpsertToolAccount(ctx, localAcc("local", "local:ep0:aaa")); err != nil {
		t.Fatalf("upsert push: %v", err)
	}
	if got := readProvider("local:ep0:aaa"); got != domain.LocalAccountProvider {
		t.Fatalf("key 1 provider = %q, want %q", got, domain.LocalAccountProvider)
	}

	// Key 2: connector push first, installations declaration second.
	if _, err := orch.UpsertToolAccount(ctx, localAcc("local", "local:ep0:bbb")); err != nil {
		t.Fatalf("upsert push: %v", err)
	}
	if _, err := orch.UpsertToolAccount(ctx, localAcc("ep0", "local:ep0:bbb")); err != nil {
		t.Fatalf("upsert declaration: %v", err)
	}
	if got := readProvider("local:ep0:bbb"); got != domain.LocalAccountProvider {
		t.Fatalf("key 2 provider = %q, want %q", got, domain.LocalAccountProvider)
	}

	// A row written by an older version with the endpoint's id as provider
	// self-fixes at the next declaration, no migration needed.
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'ep0', 'Local Server', 'local', 'local', 'local:ep0:legacy')
	`, userID); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if _, err := orch.UpsertToolAccount(ctx, localAcc("local", "local:ep0:legacy")); err != nil {
		t.Fatalf("upsert over legacy row: %v", err)
	}
	if got := readProvider("local:ep0:legacy"); got != domain.LocalAccountProvider {
		t.Fatalf("legacy row provider = %q, want %q after re-declaration", got, domain.LocalAccountProvider)
	}

	// Other account types keep their provider.
	if _, err := orch.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: userID,
		Provider:    "mistral",
		Label:       "Mistral API",
		Type:        domain.AccountTypeAPI,
		BillingTier: domain.BillingTierPaid,
		Key:         "mistral:api-1",
	}); err != nil {
		t.Fatalf("upsert api account: %v", err)
	}
	if got := readProvider("mistral:api-1"); got != "mistral" {
		t.Fatalf("api account provider = %q, want %q (unchanged)", got, "mistral")
	}

	// Both local keys are listed with provider "local".
	accs, err := orch.ListToolAccountsByOwner(ctx, userID)
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	locals := 0
	for _, acc := range accs {
		if acc.Type == domain.AccountTypeLocal {
			locals++
			if acc.Provider != domain.LocalAccountProvider {
				t.Fatalf("local account %q has provider %q, want %q", acc.Key, acc.Provider, domain.LocalAccountProvider)
			}
		}
	}
	if locals != 3 {
		t.Fatalf("got %d local accounts, want 3", locals)
	}
}
