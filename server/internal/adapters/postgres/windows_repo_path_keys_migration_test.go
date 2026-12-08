package postgres_test

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// migrationsBefore returns the embedded migrations strictly before prefix.
func migrationsBefore(t *testing.T, prefix string) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	mem := fstest.MapFS{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") || e.Name() >= prefix {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, e.Name())
		if err != nil {
			t.Fatalf("read migration %s: %v", e.Name(), err)
		}
		mem[e.Name()] = &fstest.MapFile{Data: data}
	}
	return mem
}

func TestWindowsRepoPathKeysMigration000021(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000021_")); err != nil {
		t.Fatalf("migrate pre-000021: %v", err)
	}
	old := time.Date(2026, 10, 9, 21, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 12, 8, 8, 23, 0, 0, time.UTC)

	var userID, machineID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('operator', 'Operator', 'operator@example.test', TRUE, $1) RETURNING id
	`, old).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'winbox', 'machine', FALSE, FALSE, $2) RETURNING id
	`, userID, old).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	seed := []struct {
		kind, key, state string
		at               time.Time
	}{
		// Two spellings of one repository: the recent decision must win.
		{"repository", `C:/Users/dev/alien-control`, "excluded", old},
		{"repository", `c:\users\dev\alien-control`, "confirmed", recent},
		// One spelling only, not canonical: folded.
		{"repository_zdr", `C:\Sources\Cursor-WS\`, "excluded", old},
		// Roots keep their stored spelling; POSIX and tools are untouched.
		{"root", `C:\Sources`, "confirmed", old},
		{"trusted_root", `C:\Sources`, "confirmed", old},
		{"repository", `/home/Dev/Agora`, "confirmed", old},
		{"tool", `Claude-Code`, "confirmed", old},
	}
	for _, s := range seed {
		if _, err := pool.Exec(ctx, `
			INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by)
			VALUES ($1, $2, $3, $4, $5, 'seed')`, machineID, s.kind, s.key, s.state, s.at); err != nil {
			t.Fatalf("seed choice %s %s: %v", s.kind, s.key, err)
		}
	}
	for _, ig := range []struct {
		key string
		at  time.Time
	}{{`C:/Work/Old`, old}, {`c:\work\old`, recent}, {`D:\Scratch\`, old}, {`scratch`, old}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ignored_repositories (machine_id, key, ignored_at, ignored_by)
			VALUES ($1, $2, $3, 'seed')`, machineID, ig.key, ig.at); err != nil {
			t.Fatalf("seed ignored %s: %v", ig.key, err)
		}
	}

	check := func(label string) {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT kind, key, state FROM inventory_choices WHERE machine_id = $1 ORDER BY kind, key`, machineID)
		if err != nil {
			t.Fatalf("%s: list choices: %v", label, err)
		}
		var got []string
		for rows.Next() {
			var k, key, st string
			if err := rows.Scan(&k, &key, &st); err != nil {
				t.Fatalf("%s: scan: %v", label, err)
			}
			got = append(got, k+"|"+key+"|"+st)
		}
		rows.Close()
		want := []string{
			`repository|/home/Dev/Agora|confirmed`,
			`repository|c:\users\dev\alien-control|confirmed`,
			`repository_zdr|c:\sources\cursor-ws|excluded`,
			`root|C:\Sources|confirmed`,
			`tool|Claude-Code|confirmed`,
			`trusted_root|C:\Sources|confirmed`,
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%s: choices =\n%s\nwant\n%s", label, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		igRows, err := pool.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1 ORDER BY key`, machineID)
		if err != nil {
			t.Fatalf("%s: list ignored: %v", label, err)
		}
		var ig []string
		for igRows.Next() {
			var k string
			_ = igRows.Scan(&k)
			ig = append(ig, k)
		}
		igRows.Close()
		if got, want := strings.Join(ig, ","), `c:\work\old,d:\scratch,scratch`; got != want {
			t.Fatalf("%s: ignored = %s, want %s", label, got, want)
		}
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000021: %v", err)
	}
	check("after 000021")

	// Idempotent: running the migration body again changes nothing.
	body, err := fs.ReadFile(migrations.FS, "000021_windows_repo_path_keys.sql")
	if err != nil {
		t.Fatalf("read 000021: %v", err)
	}
	if strings.Contains(strings.ToUpper(string(body)), "CONCURRENTLY") {
		t.Fatal("000021 must stay single-transaction safe")
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000021: %v", err)
	}
	check("after re-run")
}
