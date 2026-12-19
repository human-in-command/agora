package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestCapabilitiesOdeaPrefixMigration000064 upgrades a database holding the
// capability names under their former `agora/` prefix, in every place they are
// stored (the four JSONB `capabilities` columns, nested at any depth, and
// actions.type): after the migration everything reads under `odea/`, nothing is
// deleted, an unrelated key, the unprefixed historical action types and a row
// already on the new names are left as they were, and a second run changes
// nothing.
func TestCapabilitiesOdeaPrefixMigration000064(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000064_")); err != nil {
		t.Fatalf("migrate pre-000064: %v", err)
	}

	var userID, machineID, agentID, accountID, installationID, sessionID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('cap-owner', 'Cap Owner', 'cap-owner@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, capabilities)
		VALUES ($1, 'cap-box', 'machine', TRUE, $2::jsonb) RETURNING id
	`, userID, `{"agora/host.fs.browse": {"yes": true}, "unrelated": {"agora/token": 1}}`).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	// Shapes that are not an object of capabilities: an empty object, a JSON
	// null, a scalar and an array (objects nested in an array are walked, the
	// strings, null and numbers beside them are values and stay as they are).
	shapeIDs := map[string]int64{}
	for name, doc := range map[string]string{
		"empty": `{}`, "null": `null`, "scalar": `"agora/session.terminate"`,
		"array": `[{"agora/host.fs.browse": {"yes": true}}, "agora/host.fs.browse", null, 3]`,
	} {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, capabilities)
			VALUES ($1, $2, 'machine', $3::jsonb) RETURNING id
		`, userID, "cap-shape-"+name, doc).Scan(&id); err != nil {
			t.Fatalf("seed machine %s: %v", name, err)
		}
		shapeIDs[name] = id
	}
	var sqlNullID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'cap-shape-sql-null', 'machine') RETURNING id
	`, userID).Scan(&sqlNullID); err != nil {
		t.Fatalf("seed machine with SQL NULL capabilities: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, name, agent_type, repo) VALUES ($1, 'cap-agent', 'claude-code', 'example/repo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	// A tool account keeps the declaration of every machine: the names sit in
	// `present`, `missing` and `missing_codes`, at the root and per machine.
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key, capabilities)
		VALUES ($1, 'xai', 'Cap', 'subscription', 'cap-key-1', $2::jsonb) RETURNING id
	`, userID, `{
		"contract": "capabilities/v1",
		"present": {"agora/account.quota.read": {"yes": true}},
		"missing": {"agora/account.models.list": "not supported"},
		"missing_codes": {"agora/account.price.read": "unsupported"},
		"machines": {"cap-box": {"missing": {"agora/account.quota.read": "no key"}, "gaps": ["agora/host.models.list", "x"]}}
	}`).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, capabilities)
		VALUES ($1, 'claude', $2::jsonb) RETURNING id
	`, machineID, `{"agora/host.session.spawn": {"yes": true, "modes": ["a"]}, "agora/session.terminate": {"yes": false}, "launch": {"yes": true}}`).Scan(&installationID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	// Both spellings in one object (a connector already declared the new name):
	// the new one wins.
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, capabilities)
		VALUES ($1, 'cap001', 'claude', 'push', $2::jsonb) RETURNING id
	`, agentID, `{"agora/session.wake.push": {"yes": false}, "odea/session.wake.push": {"yes": true}, "agora/session.context.read": {"yes": true}}`).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	var untouchedSessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, capabilities)
		VALUES ($1, 'cap002', 'claude', 'push', $2::jsonb) RETURNING id
	`, agentID, `{"odea/session.model.read": {"yes": true}}`).Scan(&untouchedSessionID); err != nil {
		t.Fatalf("seed session already renamed: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'cap003', 'claude', 'push')`, agentID); err != nil {
		t.Fatalf("seed session without capabilities: %v", err)
	}

	actionTypes := []string{
		"agora/host.session.spawn", "agora/session.terminate", "agora/session.compact",
		"launch", "terminate", "odea/session.effort.set",
	}
	for _, typ := range actionTypes {
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_handle, depth)
			VALUES ($1, $2, 'operator', 'cap-operator@example.test', 1)
		`, typ, installationID); err != nil {
			t.Fatalf("seed action %s: %v", typ, err)
		}
	}
	var actionsBefore, sessionsBefore int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM actions), (SELECT count(*) FROM sessions)`).Scan(&actionsBefore, &sessionsBefore); err != nil {
		t.Fatalf("count before: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000064: %v", err)
	}

	jsonIs := func(table string, id int64, want string) {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT capabilities = $2::jsonb FROM `+table+` WHERE id = $1`, id, want).Scan(&ok); err != nil {
			t.Fatalf("read %s %d: %v", table, id, err)
		}
		if !ok {
			var got string
			_ = pool.QueryRow(ctx, `SELECT capabilities::text FROM `+table+` WHERE id = $1`, id).Scan(&got)
			t.Fatalf("%s %d capabilities = %s, want %s", table, id, got, want)
		}
	}
	checkAll := func() {
		t.Helper()
		jsonIs("machines", machineID, `{"odea/host.fs.browse": {"yes": true}, "unrelated": {"agora/token": 1}}`)
		jsonIs("tool_accounts", accountID, `{
			"contract": "capabilities/v1",
			"present": {"odea/account.quota.read": {"yes": true}},
			"missing": {"odea/account.models.list": "not supported"},
			"missing_codes": {"odea/account.price.read": "unsupported"},
			"machines": {"cap-box": {"missing": {"odea/account.quota.read": "no key"}, "gaps": ["agora/host.models.list", "x"]}}
		}`)
		jsonIs("installations", installationID, `{"odea/host.session.spawn": {"yes": true, "modes": ["a"]}, "odea/session.terminate": {"yes": false}, "launch": {"yes": true}}`)
		jsonIs("machines", shapeIDs["empty"], `{}`)
		jsonIs("machines", shapeIDs["null"], `null`)
		jsonIs("machines", shapeIDs["scalar"], `"agora/session.terminate"`)
		jsonIs("machines", shapeIDs["array"], `[{"odea/host.fs.browse": {"yes": true}}, "agora/host.fs.browse", null, 3]`)
		var sqlNull bool
		if err := pool.QueryRow(ctx, `SELECT capabilities IS NULL FROM machines WHERE id = $1`, sqlNullID).Scan(&sqlNull); err != nil || !sqlNull {
			t.Fatalf("SQL NULL capabilities after the migration = (%v, %v), want NULL", sqlNull, err)
		}
		jsonIs("sessions", sessionID, `{"odea/session.wake.push": {"yes": true}, "odea/session.context.read": {"yes": true}}`)
		jsonIs("sessions", untouchedSessionID, `{"odea/session.model.read": {"yes": true}}`)

		rows, err := pool.Query(ctx, `SELECT type, count(*) FROM actions GROUP BY type`)
		if err != nil {
			t.Fatalf("read action types: %v", err)
		}
		defer rows.Close()
		got := map[string]int{}
		for rows.Next() {
			var typ string
			var n int
			if err := rows.Scan(&typ, &n); err != nil {
				t.Fatalf("scan action type: %v", err)
			}
			got[typ] = n
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("read action types: %v", err)
		}
		want := map[string]int{
			"odea/host.session.spawn": 1, "odea/session.terminate": 1, "odea/session.compact": 1,
			"launch": 1, "terminate": 1, "odea/session.effort.set": 1,
		}
		if len(got) != len(want) {
			t.Fatalf("action types = %v, want %v", got, want)
		}
		for typ, n := range want {
			if got[typ] != n {
				t.Fatalf("action types = %v, want %v", got, want)
			}
		}
	}
	checkAll()

	var actionsAfter, sessionsAfter int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM actions), (SELECT count(*) FROM sessions)`).Scan(&actionsAfter, &sessionsAfter); err != nil {
		t.Fatalf("count after: %v", err)
	}
	if actionsAfter != actionsBefore || sessionsAfter != sessionsBefore {
		t.Fatalf("rows after = (%d actions, %d sessions), want (%d, %d): a row was destroyed", actionsAfter, sessionsAfter, actionsBefore, sessionsBefore)
	}

	// A second run of the very same file is a no-op.
	body, err := fs.ReadFile(migrations.FS, "000064_capabilities_odea_prefix.sql")
	if err != nil {
		t.Fatalf("read 000064: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000064: %v", err)
	}
	checkAll()
}
