package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestSessionsSpawnGoldenSourceMigration000054 seeds spawn actions in every
// recorded shape before the upgrade, then checks that 000054 backfills
// sessions.spawn_action_id and sessions.requested_level from them, and that a
// forced rerun leaves already-backfilled rows untouched.
func TestSessionsSpawnGoldenSourceMigration000054(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000054_")); err != nil {
		t.Fatalf("migrate pre-000054: %v", err)
	}

	var userID, machineID, agentID, accountID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('gs-owner', 'GS Owner', 'gs-owner@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator) VALUES ($1, 'gs-box', 'machine', TRUE) RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, name, agent_type, repo) VALUES ($1, 'gs-agent', 'claude-code', 'example/repo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO tool_accounts (owner_user_id, provider, label, type, key) VALUES ($1, 'anthropic', 'GS', 'subscription', 'gs-key-1') RETURNING id`, userID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}

	seedSession := func(code string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode)
			VALUES ($1, $2, 'claude', 'push') RETURNING id
		`, agentID, code).Scan(&id); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return id
	}
	// seedAction records one action. With targetSession nil the action links
	// through result's session_id and carries the tool account instead, which
	// is the other shape the backfill must recognise.
	seedAction := func(typ string, targetSession *int64, result, params string) int64 {
		t.Helper()
		var resultArg, paramsArg any
		if result != "" {
			resultArg = []byte(result)
		}
		if params != "" {
			paramsArg = []byte(params)
		}
		var accountArg any
		if targetSession == nil {
			accountArg = accountID
		}
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, target_tool_account_id, requester_kind, requester_handle, depth, parameters, result)
			VALUES ($1, $2, $3, 'operator', 'gs-operator@agora', 1, $4, $5) RETURNING id
		`, typ, targetSession, accountArg, paramsArg, resultArg).Scan(&id); err != nil {
			t.Fatalf("seed action %s: %v", typ, err)
		}
		return id
	}
	resultFor := func(sessionID int64) string {
		return fmt.Sprintf(`{"session_id": %d}`, sessionID)
	}

	// A: level wins over a disagreeing rank.
	sessA := seedSession("gs001")
	actA := seedAction("agora/host.session.spawn", &sessA, "", `{"level":"basic","rank":50}`)
	// B: result-linked launch, level trimmed and lowercased.
	sessB := seedSession("gs002")
	actB := seedAction("launch", nil, resultFor(sessB), `{"level":"  EXPERT "}`)
	// C: sub-level notch rank resolves to the tier above.
	sessC := seedSession("gs003")
	actC := seedAction("spawn", &sessC, "", `{"rank":29}`)
	// D: result-linked launch, numeric string level.
	sessD := seedSession("gs004")
	actD := seedAction("agora/host.session.spawn", nil, resultFor(sessD), `{"level":"10"}`)
	// E: the latest spawn action wins.
	sessE := seedSession("gs005")
	_ = seedAction("agora/host.session.spawn", &sessE, "", `{"level":"basic"}`)
	actE := seedAction("agora/host.session.spawn", &sessE, "", `{"rank":50}`)
	// F: no spawn action at all.
	sessF := seedSession("gs006")
	// G: spawn action without any level.
	sessG := seedSession("gs007")
	actG := seedAction("agora/host.session.spawn", &sessG, "", `{}`)
	// H: unknown level falls through to the rank.
	sessH := seedSession("gs008")
	actH := seedAction("agora/host.session.spawn", &sessH, "", `{"level":"unknown","rank":20}`)
	// I: a non-spawn action never backfills.
	sessI := seedSession("gs009")
	_ = seedAction("effort", &sessI, "", `{"level":"max"}`)
	// J: a rank between tiers names no level.
	sessJ := seedSession("gs010")
	actJ := seedAction("agora/host.session.spawn", &sessJ, "", `{"rank":25}`)
	// A result with a non-numeric session id must not break the upgrade.
	_ = seedAction("agora/host.session.spawn", nil, `{"session_id": "not-a-number"}`, `{"level":"max"}`)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000054: %v", err)
	}

	strPtr := func(s string) *string { return &s }
	derefInt := func(v *int64) int64 {
		if v == nil {
			return 0
		}
		return *v
	}
	derefStr := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	checkSession := func(sessionID int64, wantSpawn *int64, wantLevel *string) {
		t.Helper()
		var gotSpawn *int64
		var gotLevel *string
		if err := pool.QueryRow(ctx, `SELECT spawn_action_id, requested_level FROM sessions WHERE id = $1`, sessionID).Scan(&gotSpawn, &gotLevel); err != nil {
			t.Fatalf("read session %d: %v", sessionID, err)
		}
		if (gotSpawn == nil) != (wantSpawn == nil) || (gotSpawn != nil && wantSpawn != nil && *gotSpawn != *wantSpawn) {
			t.Fatalf("session %d spawn_action_id = %d, want %d", sessionID, derefInt(gotSpawn), derefInt(wantSpawn))
		}
		if (gotLevel == nil) != (wantLevel == nil) || (gotLevel != nil && wantLevel != nil && *gotLevel != *wantLevel) {
			t.Fatalf("session %d requested_level = %q, want %q", sessionID, derefStr(gotLevel), derefStr(wantLevel))
		}
	}

	checkSession(sessA, &actA, strPtr("basic"))
	checkSession(sessB, &actB, strPtr("expert"))
	checkSession(sessC, &actC, strPtr("advanced"))
	checkSession(sessD, &actD, strPtr("basic"))
	checkSession(sessE, &actE, strPtr("max"))
	checkSession(sessF, nil, nil)
	checkSession(sessG, &actG, nil)
	checkSession(sessH, &actH, strPtr("standard"))
	checkSession(sessI, nil, nil)
	checkSession(sessJ, &actJ, nil)

	// Idempotent rerun: forget the applied version so the migrator executes
	// 000054 again. Already-backfilled rows stay untouched; a session spawned
	// after the upgrade is backfilled by the rerun.
	sessK := seedSession("gs011")
	actK := seedAction("agora/host.session.spawn", &sessK, "", `{"level":"standard"}`)
	checkSession(sessK, nil, nil)
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '000054_sessions_spawn_golden_source.sql'`); err != nil {
		t.Fatalf("forget migration 000054: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("rerun 000054: %v", err)
	}
	checkSession(sessK, &actK, strPtr("standard"))
	checkSession(sessA, &actA, strPtr("basic"))
	checkSession(sessE, &actE, strPtr("max"))
	checkSession(sessF, nil, nil)
	checkSession(sessI, nil, nil)
}
