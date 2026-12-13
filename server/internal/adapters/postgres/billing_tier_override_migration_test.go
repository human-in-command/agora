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

// TestBillingTierOverrideMigration000052 upgrades a populated database from
// pre-000052, re-runs 000052 for idempotency, verifies CHECK constraints on
// billing_tier_override, and ensures UpsertToolAccount never overwrites an
// operator override (#503).
func TestBillingTierOverrideMigration000052(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000052_")); err != nil {
		t.Fatalf("migrate pre-000052: %v", err)
	}

	var userID, paidAccID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('override-owner', 'Override Owner', 'override-owner@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'anthropic', 'Claude Pro', 'subscription', 'paid', 'anthropic:override-1')
		RETURNING id
	`, userID).Scan(&paidAccID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}

	// Apply 000052 and re-run it to verify idempotency.
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000052: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000052_tool_account_billing_tier_override.sql")
	if err != nil {
		t.Fatalf("read 000052: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000052: %v", err)
	}

	// Existing row defaults to NULL override and NULL timestamp.
	var ov *string
	var ovAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT billing_tier_override, billing_tier_override_at
		FROM tool_accounts WHERE id = $1
	`, paidAccID).Scan(&ov, &ovAt); err != nil || ov != nil || ovAt != nil {
		t.Fatalf("existing account override=(%v, %v) err=%v, want (nil, nil)", ov, ovAt, err)
	}

	// Valid override ('free' / 'paid') succeeds; invalid values ('local', 'enterprise') fail CHECK.
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		UPDATE tool_accounts
		SET billing_tier_override = 'free', billing_tier_override_at = $1
		WHERE id = $2
	`, now, paidAccID); err != nil {
		t.Fatalf("set valid override 'free': %v", err)
	}
	for _, bad := range []string{"local", "auto", "enterprise"} {
		if _, err := pool.Exec(ctx, `
			UPDATE tool_accounts SET billing_tier_override = $1 WHERE id = $2
		`, bad, paidAccID); err == nil {
			t.Fatalf("invalid billing_tier_override %q was accepted by CHECK constraint", bad)
		}
	}

	// UpsertToolAccount must preserve billing_tier_override and billing_tier_override_at
	// even when connector sync reports a different detected billing_tier.
	orch := postgres.NewOrchestrationRepo(pool)
	upserted, err := orch.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: userID,
		Provider:    "anthropic",
		Label:       "Claude Pro Synced",
		Type:        domain.AccountTypeSubscription,
		BillingTier: domain.BillingTierPaid,
		Key:         "anthropic:override-1",
	})
	if err != nil {
		t.Fatalf("UpsertToolAccount: %v", err)
	}
	if upserted.BillingTier != domain.BillingTierPaid || upserted.BillingTierOverride != domain.BillingTierFree || upserted.BillingTierOverrideAt == nil {
		t.Fatalf("UpsertToolAccount lost override: tier=%q override=%q override_at=%v",
			upserted.BillingTier, upserted.BillingTierOverride, upserted.BillingTierOverrideAt)
	}

	accs, err := orch.ListToolAccountsByOwner(ctx, userID)
	if err != nil || len(accs) != 1 || accs[0].BillingTierOverride != domain.BillingTierFree {
		t.Fatalf("ListToolAccountsByOwner = (%+v, %v), want preserved override 'free'", accs, err)
	}
	got, err := orch.GetToolAccountByOwnerAndProvider(ctx, userID, "anthropic")
	if err != nil || got.BillingTierOverride != domain.BillingTierFree || domain.EffectiveAccountBillingTier(got) != domain.BillingTierFree {
		t.Fatalf("GetToolAccountByOwnerAndProvider = (%+v, %v), want override 'free'", got, err)
	}
}
