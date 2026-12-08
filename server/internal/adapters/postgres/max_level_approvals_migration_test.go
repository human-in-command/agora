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

func TestMaxLevelApprovalsMigration000027(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000027_")); err != nil {
		t.Fatalf("migrate pre-000027: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000027: %v", err)
	}

	var n int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM information_schema.tables
		WHERE table_name = 'max_level_approvals'
	`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("expected max_level_approvals, got n=%d err=%v", n, err)
	}

	body, err := fs.ReadFile(migrations.FS, "000027_max_level_approvals.sql")
	if err != nil {
		t.Fatalf("read 000027: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000027 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000027: %v", err)
	}
}
