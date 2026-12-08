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

func TestBlocksAttachmentIndexMigration000026(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000026_")); err != nil {
		t.Fatalf("migrate pre-000026: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000026: %v", err)
	}

	var n int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM pg_indexes
		WHERE tablename = 'blocks' AND indexname = 'ix_blocks_thread_attachment'
	`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("expected ix_blocks_thread_attachment, got n=%d err=%v", n, err)
	}

	body, err := fs.ReadFile(migrations.FS, "000026_blocks_attachment_index.sql")
	if err != nil {
		t.Fatalf("read 000026: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000026 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000026: %v", err)
	}
}
