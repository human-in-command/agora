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

// TestSpacesMigration000045 upgrades a populated database covering all four
// legacy context_tags states (untagged, work, personal, work+personal) plus a
// user with only untagged repositories, then verifies constraints, cascade
// deletes, and idempotence on re-execution.
func TestSpacesMigration000045(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000045_")); err != nil {
		t.Fatalf("migrate pre-000045: %v", err)
	}

	var aliceID, bobID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('alice-spaces', 'Alice Spaces', 'alice-spaces@example.test')
		RETURNING id
	`).Scan(&aliceID); err != nil {
		t.Fatalf("seed alice: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('bob-spaces', 'Bob Spaces', 'bob-spaces@example.test')
		RETURNING id
	`).Scan(&bobID); err != nil {
		t.Fatalf("seed bob: %v", err)
	}

	seedRepo := func(ownerID int64, key, name string, tags []string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO repositories (owner_user_id, canonical_key, display_name, context_tags)
			VALUES ($1, $2, $3, $4)
			RETURNING id
		`, ownerID, key, name, tags).Scan(&id); err != nil {
			t.Fatalf("seed repo %s: %v", name, err)
		}
		return id
	}

	repoUntagged := seedRepo(aliceID, "github.com/acme/untagged", "untagged", []string{})
	repoWork := seedRepo(aliceID, "github.com/acme/work", "work-only", []string{"work"})
	repoPersonal := seedRepo(aliceID, "github.com/acme/personal", "personal-only", []string{"personal"})
	repoBoth := seedRepo(aliceID, "github.com/acme/both", "both-tags", []string{"work", "personal"})
	bobRepoUntagged := seedRepo(bobID, "github.com/acme/bob-untagged", "bob-untagged", []string{})

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000045: %v", err)
	}

	type spaceRow struct {
		Key       string
		Label     string
		IsDefault bool
	}
	readUserSpaces := func(ownerID int64) []spaceRow {
		t.Helper()
		rows, err := pool.Query(ctx, `
			SELECT key, label, is_default
			FROM spaces
			WHERE owner_user_id = $1
			ORDER BY is_default DESC, key ASC
		`, ownerID)
		if err != nil {
			t.Fatalf("query spaces for user %d: %v", ownerID, err)
		}
		defer rows.Close()
		var out []spaceRow
		for rows.Next() {
			var s spaceRow
			if err := rows.Scan(&s.Key, &s.Label, &s.IsDefault); err != nil {
				t.Fatalf("scan space: %v", err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate spaces: %v", err)
		}
		return out
	}

	wantAliceSpaces := []spaceRow{
		{Key: "default", Label: "Défaut", IsDefault: true},
		{Key: "personal", Label: "Perso", IsDefault: false},
		{Key: "work", Label: "Pro", IsDefault: false},
	}
	if got := readUserSpaces(aliceID); !reflect.DeepEqual(got, wantAliceSpaces) {
		t.Fatalf("alice spaces = %#v, want %#v", got, wantAliceSpaces)
	}

	// Bob only has untagged repositories: neither work nor personal space should be created.
	wantBobSpaces := []spaceRow{
		{Key: "default", Label: "Défaut", IsDefault: true},
	}
	if got := readUserSpaces(bobID); !reflect.DeepEqual(got, wantBobSpaces) {
		t.Fatalf("bob spaces = %#v, want %#v", got, wantBobSpaces)
	}

	readRepoState := func(repoID int64) (allSpaces bool, spaceKeys []string, legacyTags []string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			SELECT all_spaces, context_tags FROM repositories WHERE id = $1
		`, repoID).Scan(&allSpaces, &legacyTags); err != nil {
			t.Fatalf("read repo %d: %v", repoID, err)
		}
		rows, err := pool.Query(ctx, `
			SELECT s.key
			FROM repository_spaces rs
			JOIN spaces s ON s.id = rs.space_id
			WHERE rs.repository_id = $1
			ORDER BY s.key ASC
		`, repoID)
		if err != nil {
			t.Fatalf("query repository_spaces for %d: %v", repoID, err)
		}
		defer rows.Close()
		spaceKeys = []string{}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatalf("scan space key: %v", err)
			}
			spaceKeys = append(spaceKeys, k)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate space keys: %v", err)
		}
		return allSpaces, spaceKeys, legacyTags
	}

	checkRepo := func(name string, repoID int64, wantAll bool, wantKeys, wantLegacy []string) {
		t.Helper()
		gotAll, gotKeys, gotLegacy := readRepoState(repoID)
		if gotAll != wantAll {
			t.Fatalf("%s: all_spaces = %v, want %v", name, gotAll, wantAll)
		}
		if !reflect.DeepEqual(gotKeys, wantKeys) {
			t.Fatalf("%s: space keys = %#v, want %#v", name, gotKeys, wantKeys)
		}
		if !reflect.DeepEqual(gotLegacy, wantLegacy) {
			t.Fatalf("%s: legacy context_tags = %#v, want %#v (must stay intact)", name, gotLegacy, wantLegacy)
		}
	}

	checkRepo("untagged", repoUntagged, true, []string{}, []string{})
	checkRepo("work", repoWork, false, []string{"work"}, []string{"work"})
	checkRepo("personal", repoPersonal, false, []string{"personal"}, []string{"personal"})
	checkRepo("both", repoBoth, false, []string{"personal", "work"}, []string{"work", "personal"})
	checkRepo("bob-untagged", bobRepoUntagged, true, []string{}, []string{})

	// Partial unique index spaces_one_default must reject a second default space per user.
	if _, err := pool.Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default)
		VALUES ($1, 'second-default', 'Second', TRUE)
	`, aliceID); err == nil {
		t.Fatal("spaces_one_default must reject a second default space for the same user")
	}

	// CHECK constraint must reject reserved key 'all' and uppercase keys.
	if _, err := pool.Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default)
		VALUES ($1, 'all', 'All', FALSE)
	`, aliceID); err == nil {
		t.Fatal("spaces key check must reject reserved key 'all'")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default)
		VALUES ($1, 'Work', 'Upper', FALSE)
	`, bobID); err == nil {
		t.Fatal("spaces key check must reject uppercase keys")
	}

	// Mutate post-migration state before re-running to verify idempotence preserves changes.
	if _, err := pool.Exec(ctx, `UPDATE repositories SET all_spaces = FALSE WHERE id = $1`, repoUntagged); err != nil {
		t.Fatalf("flip all_spaces before re-run: %v", err)
	}

	body, err := fs.ReadFile(migrations.FS, "000045_spaces.sql")
	if err != nil {
		t.Fatalf("read 000045: %v", err)
	}
	if strings.Contains(strings.ToUpper(string(body)), "CONCURRENTLY") {
		t.Fatal("000045 must stay single-transaction safe")
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000045: %v", err)
	}

	checkRepo("untagged after re-run", repoUntagged, false, []string{}, []string{})
	checkRepo("both after re-run", repoBoth, false, []string{"personal", "work"}, []string{"work", "personal"})
	if got := readUserSpaces(aliceID); !reflect.DeepEqual(got, wantAliceSpaces) {
		t.Fatalf("alice spaces after re-run = %#v, want %#v", got, wantAliceSpaces)
	}

	// Verify ON DELETE CASCADE removes repository_spaces rows when a space is deleted.
	if _, err := pool.Exec(ctx, `DELETE FROM spaces WHERE owner_user_id = $1 AND key = 'work'`, aliceID); err != nil {
		t.Fatalf("delete alice work space: %v", err)
	}
	checkRepo("work after space delete", repoWork, false, []string{}, []string{"work"})
	checkRepo("both after space delete", repoBoth, false, []string{"personal"}, []string{"work", "personal"})
}
