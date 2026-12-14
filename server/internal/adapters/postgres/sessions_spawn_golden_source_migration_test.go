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
// sessions.spawn_action_id from them, and that a forced rerun leaves
// already-backfilled rows untouched.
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

	// A: target_session_id linked canonical spawn action.
	sessA := seedSession("gs001")
	actA := seedAction("agora/host.session.spawn", &sessA, "", `{"level":"basic"}`)
	// B: result-linked legacy launch action.
	sessB := seedSession("gs002")
	actB := seedAction("launch", nil, resultFor(sessB), `{"level":"expert"}`)
	// C: target_session_id linked legacy spawn action.
	sessC := seedSession("gs003")
	actC := seedAction("spawn", &sessC, "", `{"rank":29}`)
	// D: latest spawn action wins when several targeted the session.
	sessD := seedSession("gs004")
	_ = seedAction("agora/host.session.spawn", &sessD, "", `{"level":"basic"}`)
	actD := seedAction("agora/host.session.spawn", &sessD, "", `{"rank":50}`)
	// E: no spawn action at all.
	sessE := seedSession("gs005")
	// F: a non-spawn action never backfills.
	sessF := seedSession("gs006")
	_ = seedAction("effort", &sessF, "", `{"level":"max"}`)
	// A result with a non-numeric session id must not break the upgrade.
	_ = seedAction("agora/host.session.spawn", nil, `{"session_id": "not-a-number"}`, `{"level":"max"}`)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000054: %v", err)
	}

	derefInt := func(v *int64) int64 {
		if v == nil {
			return 0
		}
		return *v
	}
	checkSession := func(sessionID int64, wantSpawn *int64) {
		t.Helper()
		var gotSpawn *int64
		if err := pool.QueryRow(ctx, `SELECT spawn_action_id FROM sessions WHERE id = $1`, sessionID).Scan(&gotSpawn); err != nil {
			t.Fatalf("read session %d: %v", sessionID, err)
		}
		if (gotSpawn == nil) != (wantSpawn == nil) || (gotSpawn != nil && wantSpawn != nil && *gotSpawn != *wantSpawn) {
			t.Fatalf("session %d spawn_action_id = %d, want %d", sessionID, derefInt(gotSpawn), derefInt(wantSpawn))
		}
	}

	checkSession(sessA, &actA)
	checkSession(sessB, &actB)
	checkSession(sessC, &actC)
	checkSession(sessD, &actD)
	checkSession(sessE, nil)
	checkSession(sessF, nil)

	// Idempotent rerun: forget the applied version so the migrator executes
	// 000054 again. Already-backfilled rows stay untouched; a session spawned
	// after the upgrade is backfilled by the rerun.
	sessG := seedSession("gs007")
	actG := seedAction("agora/host.session.spawn", &sessG, "", `{"level":"standard"}`)
	checkSession(sessG, nil)
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '000054_sessions_spawn_golden_source.sql'`); err != nil {
		t.Fatalf("forget migration 000054: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("rerun 000054: %v", err)
	}
	checkSession(sessG, &actG)
	checkSession(sessA, &actA)
	checkSession(sessD, &actD)
	checkSession(sessE, nil)
	checkSession(sessF, nil)
}
