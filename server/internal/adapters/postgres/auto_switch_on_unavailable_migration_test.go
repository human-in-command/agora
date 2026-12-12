package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestAutoSwitchOnUnavailableMigration000044 upgrades a database holding users
// with auto_switch_on_quota true and false: their choices are preserved on
// auto_switch_on_unavailable, and re-running the migration is a safe no-op.
func TestAutoSwitchOnUnavailableMigration000044(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000044_")); err != nil {
		t.Fatalf("migrate pre-000044: %v", err)
	}
	var enabledUserID, disabledUserID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, auto_switch_on_quota)
		VALUES ('switch-on', 'Switch On', 'switch-on@example.test', TRUE)
		RETURNING id
	`).Scan(&enabledUserID); err != nil {
		t.Fatalf("seed enabled user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, auto_switch_on_quota)
		VALUES ('switch-off', 'Switch Off', 'switch-off@example.test', FALSE)
		RETURNING id
	`).Scan(&disabledUserID); err != nil {
		t.Fatalf("seed disabled user: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000044: %v", err)
	}

	// Flip the setting on the upgraded column, then re-run 000044 to prove
	// idempotence does not overwrite post-migration changes.
	workerRepo := postgres.NewWorkerRepo(pool)
	gotEnabled, err := workerRepo.GetOwnerAutoSwitchOnUnavailable(ctx, enabledUserID)
	if err != nil || !gotEnabled {
		t.Fatalf("enabled user after migration = (%v, %v), want (true, nil)", gotEnabled, err)
	}
	gotDisabled, err := workerRepo.GetOwnerAutoSwitchOnUnavailable(ctx, disabledUserID)
	if err != nil || gotDisabled {
		t.Fatalf("disabled user after migration = (%v, %v), want (false, nil)", gotDisabled, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE users SET auto_switch_on_unavailable = FALSE WHERE id = $1`, enabledUserID); err != nil {
		t.Fatalf("flip upgraded setting: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000044_auto_switch_on_unavailable.sql")
	if err != nil {
		t.Fatalf("read 000044: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000044: %v", err)
	}
	gotAfterRerun, err := workerRepo.GetOwnerAutoSwitchOnUnavailable(ctx, enabledUserID)
	if err != nil || gotAfterRerun {
		t.Fatalf("enabled user after idempotent re-run = (%v, %v), want (false, nil)", gotAfterRerun, err)
	}
}
