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

// TestLaunchWeightsMigration000040 upgrades a database in use: every subscription starts
// at the normal weight, a weight set holds for the provider, and the migration can run
// twice.
func TestLaunchWeightsMigration000040(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000040_")); err != nil {
		t.Fatalf("migrate pre-000040: %v", err)
	}
	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('weight-owner', 'Owner', 'weight-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key) VALUES
		($1, 'google', 'Google', 'subscription', 'google:1'),
		($1, 'google', 'Google', 'subscription', 'google:2'),
		($1, 'anthropic', 'Claude', 'subscription', 'anthropic:1')
	`, userID); err != nil {
		t.Fatalf("seed tool accounts: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000040: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000040_launch_weights.sql")
	if err != nil {
		t.Fatalf("read 000040: %v", err)
	}

	check := func(want map[string]domain.LaunchWeight) {
		t.Helper()
		ofLaunches, err := postgres.NewOrchestrationRepo(pool).ListToolAccountsByOwner(ctx, userID)
		if err != nil || len(ofLaunches) != 3 {
			t.Fatalf("ListToolAccountsByOwner = (%v, %v), want three accounts", ofLaunches, err)
		}
		ofWorker, err := postgres.NewWorkerRepo(pool).ListOwnerToolAccounts(ctx, userID)
		if err != nil || len(ofWorker) != 3 {
			t.Fatalf("ListOwnerToolAccounts = (%v, %v), want three accounts", ofWorker, err)
		}
		for _, acc := range append(ofLaunches, ofWorker...) {
			if acc.Weight != want[acc.Provider] {
				t.Fatalf("weight of %s = %q, want %q", acc.Key, acc.Weight, want[acc.Provider])
			}
		}
	}
	check(map[string]domain.LaunchWeight{"google": domain.WeightNormal, "anthropic": domain.WeightNormal})
	if _, err := pool.Exec(ctx, `INSERT INTO launch_weights (owner_user_id, provider, weight) VALUES ($1, 'google', 'more')`, userID); err != nil {
		t.Fatalf("set a weight: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000040: %v", err)
	}
	check(map[string]domain.LaunchWeight{"google": domain.WeightMore, "anthropic": domain.WeightNormal})
}
