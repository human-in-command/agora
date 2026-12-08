package postgres_test

import (
	"context"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

func TestTeamContextTagsMigration000025(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000025_")); err != nil {
		t.Fatalf("migrate pre-000025: %v", err)
	}

	tCreated := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)

	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at)
		VALUES ('Acme', $1) RETURNING id
	`, tCreated).Scan(&orgID); err != nil {
		t.Fatalf("seed organization: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Platform', FALSE, $2) RETURNING id
	`, orgID, tCreated).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000025: %v", err)
	}

	readTags := func(label string) []string {
		t.Helper()
		var tags []string
		if err := pool.QueryRow(ctx, `SELECT context_tags FROM teams WHERE id = $1`, teamID).Scan(&tags); err != nil {
			t.Fatalf("%s: read teams.context_tags: %v", label, err)
		}
		return tags
	}

	if got := readTags("after 000025"); got == nil || len(got) != 0 {
		t.Fatalf("existing team context_tags = %#v, want empty non-nil slice", got)
	}

	for _, valid := range [][]string{
		{"work"},
		{"personal"},
		{"personal", "work"},
		{},
	} {
		if _, err := pool.Exec(ctx, `UPDATE teams SET context_tags = $1 WHERE id = $2`, valid, teamID); err != nil {
			t.Fatalf("valid update %v failed: %v", valid, err)
		}
		if got := readTags("after valid update"); !reflect.DeepEqual(got, valid) {
			t.Fatalf("context_tags = %#v, want %#v", got, valid)
		}
	}

	if _, err := pool.Exec(ctx, `UPDATE teams SET context_tags = ARRAY['other'] WHERE id = $1`, teamID); err == nil {
		t.Fatal("CHECK constraint must reject unknown tag 'other'")
	}
	if _, err := pool.Exec(ctx, `UPDATE teams SET context_tags = ARRAY['work', 'hobby'] WHERE id = $1`, teamID); err == nil {
		t.Fatal("CHECK constraint must reject partially invalid tag array")
	}

	// Set a non-empty value before re-running to verify idempotency preserves existing data.
	if _, err := pool.Exec(ctx, `UPDATE teams SET context_tags = ARRAY['work'] WHERE id = $1`, teamID); err != nil {
		t.Fatalf("set work tag before re-run: %v", err)
	}

	body, err := fs.ReadFile(migrations.FS, "000025_team_context_tags.sql")
	if err != nil {
		t.Fatalf("read 000025: %v", err)
	}
	if strings.Contains(strings.ToUpper(string(body)), "CONCURRENTLY") {
		t.Fatal("000025 must stay single-transaction safe")
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000025: %v", err)
	}
	if got := readTags("after re-run"); !reflect.DeepEqual(got, []string{"work"}) {
		t.Fatalf("context_tags after idempotent re-run = %#v, want [work]", got)
	}
}
