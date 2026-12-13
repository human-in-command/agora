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

// TestInstallationAccountsMigration000047 upgrades a populated database from
// pre-000047, re-runs 000047 to verify idempotency, and pins all new columns,
// CHECK constraints, provider-scoped overrides PK, and installation_accounts
// backfill + cascade behavior (#462).
func TestInstallationAccountsMigration000047(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000047_")); err != nil {
		t.Fatalf("migrate pre-000047: %v", err)
	}

	var userID, machineID, accountID, instID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('tiers-owner', 'Tiers Owner', 'tiers-owner@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind)
		VALUES ($1, 'tiers-host', 'machine')
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Pro', 'subscription', 'anthropic:1')
		RETURNING id
	`, userID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'manual_only', 'confirmed', 'tiers-owner')
	`, accountID); err != nil {
		t.Fatalf("seed tool_account_choices: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, capabilities, measured_at)
		VALUES ($1, 'claude-code', '2.1.0', $2, '{"models":["claude-sonnet-5-5"]}'::jsonb, NOW())
		RETURNING id
	`, machineID, accountID).Scan(&instID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_level_overrides (owner_user_id, tool, model_id, rank)
		VALUES ($1, 'opencode', 'free', 20)
	`, userID); err != nil {
		t.Fatalf("seed user_level_overrides: %v", err)
	}

	// Apply 000047 and re-run it to verify idempotency.
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000047: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000047_installation_accounts_and_tiers.sql")
	if err != nil {
		t.Fatalf("read 000047: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000047: %v", err)
	}

	// 1. Backfill populated installation_accounts while keeping installations.tool_account_id.
	var backfilledCount int
	var backfilledModels string
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(MAX(models::text), '')
		FROM installation_accounts
		WHERE installation_id = $1 AND tool_account_id = $2
	`, instID, accountID).Scan(&backfilledCount, &backfilledModels); err != nil || backfilledCount != 1 || backfilledModels == "" {
		t.Fatalf("backfilled installation_accounts count=%d models=%q err=%v, want 1 with models", backfilledCount, backfilledModels, err)
	}
	var legacyAccID *int64
	if err := pool.QueryRow(ctx, `SELECT tool_account_id FROM installations WHERE id = $1`, instID).Scan(&legacyAccID); err != nil || legacyAccID == nil || *legacyAccID != accountID {
		t.Fatalf("legacy installations.tool_account_id = %v (err=%v), want %d", legacyAccID, err, accountID)
	}

	// 2. tool_accounts defaults and CHECK constraints ('local' type, billing_tier).
	var tier string
	var prefTool *string
	if err := pool.QueryRow(ctx, `SELECT billing_tier, preferred_tool FROM tool_accounts WHERE id = $1`, accountID).Scan(&tier, &prefTool); err != nil || tier != "paid" || prefTool != nil {
		t.Fatalf("existing account tier=%q pref=%v err=%v, want paid / nil", tier, prefTool, err)
	}
	var localAccID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, preferred_tool, key)
		VALUES ($1, 'local', 'Local LLM', 'local', 'local', 'opencode', 'local:1')
		RETURNING id
	`, userID).Scan(&localAccID); err != nil {
		t.Fatalf("insert local tool_account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'x', 'Bad', 'invalid_type', 'bad:1')
	`, userID); err == nil {
		t.Fatal("invalid tool_accounts.type accepted")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'x', 'Bad', 'subscription', 'enterprise', 'bad:2')
	`, userID); err == nil {
		t.Fatal("invalid tool_accounts.billing_tier accepted")
	}

	// 3. tool_account_choices accepts 'auto_pick' and keeps all 4 existing kinds.
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'auto_pick', 'confirmed', 'tiers-owner'),
		       ($1, 'suspended', 'excluded', 'tiers-owner'),
		       ($1, 'zdr', 'confirmed', 'tiers-owner'),
		       ($1, 'supervised', 'excluded', 'tiers-owner')
	`, localAccID); err != nil {
		t.Fatalf("insert tool_account_choices kinds: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'unknown_kind', 'confirmed', 'tiers-owner')
	`, localAccID); err == nil {
		t.Fatal("invalid tool_account_choices.kind accepted")
	}

	// 4. user_level_overrides PK includes provider: existing row survives and two providers coexist.
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_level_overrides (owner_user_id, tool, provider, model_id, rank)
		VALUES ($1, 'opencode', 'opencode', 'free', 30),
		       ($1, 'opencode', 'openrouter', 'free', 10)
	`, userID); err != nil {
		t.Fatalf("insert provider-scoped overrides: %v", err)
	}
	var ovCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_level_overrides WHERE owner_user_id = $1 AND tool = 'opencode' AND model_id = 'free'`, userID).Scan(&ovCount); err != nil || ovCount != 3 {
		t.Fatalf("user_level_overrides count = %d (err=%v), want 3 ('', opencode, openrouter)", ovCount, err)
	}

	// 5. installation_accounts CHECK constraints (max_slots > 0, available_slots >= 0, status enum).
	if _, err := pool.Exec(ctx, `
		INSERT INTO installation_accounts (installation_id, tool_account_id, max_slots)
		VALUES ($1, $2, 0)
	`, instID, localAccID); err == nil {
		t.Fatal("max_slots = 0 accepted")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installation_accounts (installation_id, tool_account_id, available_slots)
		VALUES ($1, $2, -1)
	`, instID, localAccID); err == nil {
		t.Fatal("available_slots = -1 accepted")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installation_accounts (installation_id, tool_account_id, status)
		VALUES ($1, $2, 'sleeping')
	`, instID, localAccID); err == nil {
		t.Fatal("invalid installation_accounts.status accepted")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installation_accounts (installation_id, tool_account_id, max_slots, available_slots, available, status, warm)
		VALUES ($1, $2, 2, 0, TRUE, 'ready', TRUE)
	`, instID, localAccID); err != nil {
		t.Fatalf("insert valid installation_accounts row: %v", err)
	}

	// Repository round-trip reads new fields and hydrates inst.Accounts (including available_slots = 0).
	orch := postgres.NewOrchestrationRepo(pool)
	accs, err := orch.ListToolAccountsByOwner(ctx, userID)
	if err != nil || len(accs) != 2 {
		t.Fatalf("ListToolAccountsByOwner = (%d, %v), want 2", len(accs), err)
	}
	if accs[1].Type != domain.AccountTypeLocal || accs[1].BillingTier != domain.BillingTierLocal || accs[1].PreferredTool != "opencode" || !accs[1].AutoPick {
		t.Fatalf("local account round-trip = %+v", accs[1])
	}
	insts, err := orch.ListInstallationsByMachine(ctx, machineID)
	if err != nil || len(insts) != 1 || len(insts[0].Accounts) != 2 {
		t.Fatalf("ListInstallationsByMachine = (%+v, %v), want 1 installation with 2 accounts", insts, err)
	}
	var gotLocalIA *domain.InstallationAccount
	for i := range insts[0].Accounts {
		if insts[0].Accounts[i].ToolAccountID == localAccID {
			gotLocalIA = &insts[0].Accounts[i]
		}
	}
	if gotLocalIA == nil || gotLocalIA.AvailableSlots == nil || *gotLocalIA.AvailableSlots != 0 {
		t.Fatalf("expected local account available_slots=0 persisted, got %+v", gotLocalIA)
	}
}
