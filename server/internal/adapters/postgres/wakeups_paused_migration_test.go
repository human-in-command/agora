package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestWakeupsPausedMigration000046 upgrades a populated database to add
// users.wakeups_paused defaulting to FALSE, and verifies re-running the
// migration is an idempotent no-op that preserves toggled values.
func TestWakeupsPausedMigration000046(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000046_")); err != nil {
		t.Fatalf("migrate pre-000046: %v", err)
	}
	var userA, userB int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('pause-owner-a', 'Pause Owner A', 'pause-owner-a@example.test')
		RETURNING id
	`).Scan(&userA); err != nil {
		t.Fatalf("seed user A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('pause-owner-b', 'Pause Owner B', 'pause-owner-b@example.test')
		RETURNING id
	`).Scan(&userB); err != nil {
		t.Fatalf("seed user B: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000046: %v", err)
	}

	workerRepo := postgres.NewWorkerRepo(pool)
	gotA, err := workerRepo.GetOwnerWakeupsPaused(ctx, userA)
	if err != nil || gotA {
		t.Fatalf("user A after migration = (%v, %v), want (false, nil)", gotA, err)
	}
	gotB, err := workerRepo.GetOwnerWakeupsPaused(ctx, userB)
	if err != nil || gotB {
		t.Fatalf("user B after migration = (%v, %v), want (false, nil)", gotB, err)
	}

	// Enable pause on user A, then re-run 000046 to prove idempotence preserves it.
	if _, err := pool.Exec(ctx, `UPDATE users SET wakeups_paused = TRUE WHERE id = $1`, userA); err != nil {
		t.Fatalf("enable wakeups_paused on user A: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000046_wakeups_paused.sql")
	if err != nil {
		t.Fatalf("read 000046: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000046: %v", err)
	}
	gotAAfterRerun, err := workerRepo.GetOwnerWakeupsPaused(ctx, userA)
	if err != nil || !gotAAfterRerun {
		t.Fatalf("user A after idempotent re-run = (%v, %v), want (true, nil)", gotAAfterRerun, err)
	}
	gotBAfterRerun, err := workerRepo.GetOwnerWakeupsPaused(ctx, userB)
	if err != nil || gotBAfterRerun {
		t.Fatalf("user B after idempotent re-run = (%v, %v), want (false, nil)", gotBAfterRerun, err)
	}
}
