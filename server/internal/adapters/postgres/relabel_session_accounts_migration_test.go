package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestRelabelSessionAccountsMigration000055 seeds misattributed and ambiguous
// sessions before the upgrade, verifies that 000055 relabels only unambiguous
// cases (and syncs their linked spawn actions), leaves ambiguous or model-less
// sessions untouched, and is idempotent on rerun.
func TestRelabelSessionAccountsMigration000055(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000055_")); err != nil {
		t.Fatalf("migrate pre-000055: %v", err)
	}

	var userID, machineID, opencodeAgentID, claudeAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('rl-owner', 'RL Owner', 'rl-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'rl-box', 'machine', TRUE) RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'rl-opencode', 'opencode', 'example/repo') RETURNING id
	`, machineID).Scan(&opencodeAgentID); err != nil {
		t.Fatalf("seed opencode agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'rl-claude', 'claude-code', 'example/repo') RETURNING id
	`, machineID).Scan(&claudeAgentID); err != nil {
		t.Fatalf("seed claude agent: %v", err)
	}

	seedAccount := func(provider, label, accType, tier, key string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id
		`, userID, provider, label, accType, tier, key).Scan(&id); err != nil {
			t.Fatalf("seed account %s/%s: %v", provider, key, err)
		}
		return id
	}

	zenAccID := seedAccount("opencode", "OpenCode Zen", "subscription", "free", "opencode:zen")
	localAccID := seedAccount("localbox", "Local Box", "local", "local", "localbox:main")
	orAcc1ID := seedAccount("openrouter", "OpenRouter 1", "subscription", "free", "openrouter:1")
	orAcc2ID := seedAccount("openrouter", "OpenRouter 2", "subscription", "free", "openrouter:2")
	kiloAccID := seedAccount("kilo", "Kilo Free", "subscription", "free", "kilo:free")
	reqAccID := seedAccount("requesty", "Requesty", "subscription", "paid", "requesty:main")
	anthAccID := seedAccount("anthropic", "Claude Max", "subscription", "paid", "anthropic:main")

	var opencodeInstID, claudeInstID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, capabilities)
		VALUES ($1, 'opencode', '1.2.0', $2, '{"models":["opencode/zen-free","localbox/qwen-35b","openrouter/openrouter/free","kilo/z-ai/glm-5.3:free"]}'::jsonb)
		RETURNING id
	`, machineID, zenAccID).Scan(&opencodeInstID); err != nil {
		t.Fatalf("seed opencode installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, capabilities)
		VALUES ($1, 'claude-code', '2.1.0', $2, '{"models":["claude-sonnet-5-5"]}'::jsonb)
		RETURNING id
	`, machineID, anthAccID).Scan(&claudeInstID); err != nil {
		t.Fatalf("seed claude installation: %v", err)
	}

	bindIA := func(instID, accID int64, models string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO installation_accounts (installation_id, tool_account_id, models)
			VALUES ($1, $2, $3::jsonb)
		`, instID, accID, models); err != nil {
			t.Fatalf("seed installation_account (%d,%d): %v", instID, accID, err)
		}
	}
	bindIA(opencodeInstID, zenAccID, `["opencode/zen-free"]`)
	bindIA(opencodeInstID, localAccID, `["localbox/qwen-35b"]`)
	bindIA(opencodeInstID, orAcc1ID, `[{"id":"openrouter/openrouter/free"}]`)
	bindIA(opencodeInstID, orAcc2ID, `[{"id":"openrouter/openrouter/free"}]`)
	bindIA(opencodeInstID, kiloAccID, `[{"id":"kilo/z-ai/glm-5.3:free"}]`)
	bindIA(opencodeInstID, reqAccID, `[{"id":"requesty/coding/gemini-2.5-pro"}]`)
	bindIA(claudeInstID, anthAccID, `["claude-sonnet-5-5"]`)

	seedSessionWithAction := func(agentID int64, code, adapter string, instID, accID *int64, sessModel, actionParams string) (int64, *int64) {
		t.Helper()
		var actID *int64
		if actionParams != "" {
			var id int64
			if err := pool.QueryRow(ctx, `
				INSERT INTO actions (type, target_installation_id, target_tool_account_id, requester_kind, requester_handle, depth, parameters)
				VALUES ('agora/host.session.spawn', $1, $2, 'operator', 'rl-owner@agora', 1, $3::jsonb) RETURNING id
			`, instID, accID, actionParams).Scan(&id); err != nil {
				t.Fatalf("seed spawn action for %s: %v", code, err)
			}
			actID = &id
		}
		var modelArg any
		if sessModel != "" {
			modelArg = sessModel
		}
		var sid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, installation_id, tool_account_id, model, spawn_action_id)
			VALUES ($1, $2, $3, 'push', $4, $5, $6, $7) RETURNING id
		`, agentID, code, adapter, instID, accID, modelArg, actID).Scan(&sid); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return sid, actID
	}

	// 1. Misattributed local model on opencode (tagged Zen instead of localbox) -> relabeled to localAccID.
	sessLocal, actLocal := seedSessionWithAction(
		opencodeAgentID, "rl001", "opencode", &opencodeInstID, &zenAccID,
		"localbox/qwen-35b", `{"tool":"opencode","model":"localbox/qwen-35b"}`,
	)
	// 2. Object-format ia.models (kilo) with NULL session.model, model only in spawn_action -> relabeled to kiloAccID.
	sessKilo, actKilo := seedSessionWithAction(
		opencodeAgentID, "rl002", "opencode", nil, &zenAccID,
		"", `{"tool":"opencode","model":"kilo/z-ai/glm-5.3:free"}`,
	)
	// 2b. Misattributed requesty model on opencode (tagged Zen instead of Requesty) -> relabeled to reqAccID.
	sessRequesty, actRequesty := seedSessionWithAction(
		opencodeAgentID, "rl02b", "opencode", &opencodeInstID, &zenAccID,
		"requesty/coding/gemini-2.5-pro", `{"tool":"opencode","model":"requesty/coding/gemini-2.5-pro"}`,
	)
	// 3. Historical withdrawn model with unambiguous provider prefix (localbox/old-v1) -> relabeled to localAccID.
	sessHist, _ := seedSessionWithAction(
		opencodeAgentID, "rl003", "opencode", nil, &zenAccID,
		"localbox/old-v1", "",
	)
	// 4. Ambiguous model shared by two openrouter accounts -> must stay zenAccID (untouched).
	sessAmbig, actAmbig := seedSessionWithAction(
		opencodeAgentID, "rl004", "opencode", &opencodeInstID, &zenAccID,
		"openrouter/openrouter/free", `{"tool":"opencode","model":"openrouter/openrouter/free"}`,
	)
	// 5. Ambiguous historical prefix (openrouter/old:free, 2 owner accounts) -> untouched.
	sessAmbigPrefix, _ := seedSessionWithAction(
		opencodeAgentID, "rl005", "opencode", &opencodeInstID, &zenAccID,
		"openrouter/old:free", "",
	)
	// 6. Model-less / auto session -> untouched.
	sessAuto, _ := seedSessionWithAction(
		opencodeAgentID, "rl006", "opencode", &opencodeInstID, &zenAccID,
		"auto", "",
	)
	// 7. Already-correct session -> untouched.
	sessCorrect, _ := seedSessionWithAction(
		claudeAgentID, "rl007", "claude", &claudeInstID, &anthAccID,
		"claude-sonnet-5-5", "",
	)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000055: %v", err)
	}

	assertAccount := func(label string, sessionID int64, actionID *int64, wantAccID int64) {
		t.Helper()
		var gotSess *int64
		if err := pool.QueryRow(ctx, `SELECT tool_account_id FROM sessions WHERE id = $1`, sessionID).Scan(&gotSess); err != nil {
			t.Fatalf("%s: read session %d: %v", label, sessionID, err)
		}
		if gotSess == nil || *gotSess != wantAccID {
			t.Fatalf("%s: session tool_account_id = %v, want %d", label, gotSess, wantAccID)
		}
		if actionID != nil {
			var gotAct *int64
			if err := pool.QueryRow(ctx, `SELECT target_tool_account_id FROM actions WHERE id = $1`, *actionID).Scan(&gotAct); err != nil {
				t.Fatalf("%s: read action %d: %v", label, *actionID, err)
			}
			if gotAct == nil || *gotAct != wantAccID {
				t.Fatalf("%s: action target_tool_account_id = %v, want %d", label, gotAct, wantAccID)
			}
		}
	}

	assertAccount("local direct match", sessLocal, actLocal, localAccID)
	assertAccount("kilo spawn_action model", sessKilo, actKilo, kiloAccID)
	assertAccount("requesty direct match", sessRequesty, actRequesty, reqAccID)
	assertAccount("historical unique prefix", sessHist, nil, localAccID)
	assertAccount("ambiguous direct match untouched", sessAmbig, actAmbig, zenAccID)
	assertAccount("ambiguous prefix untouched", sessAmbigPrefix, nil, zenAccID)
	assertAccount("auto untouched", sessAuto, nil, zenAccID)
	assertAccount("already correct untouched", sessCorrect, nil, anthAccID)

	// Idempotent rerun: forget 000055 and run MigrateFromFS again.
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '000055_relabel_session_accounts.sql'`); err != nil {
		t.Fatalf("forget migration 000055: %v", err)
	}
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("rerun 000055: %v", err)
	}
	assertAccount("rerun local", sessLocal, actLocal, localAccID)
	assertAccount("rerun kilo", sessKilo, actKilo, kiloAccID)
	assertAccount("rerun requesty", sessRequesty, actRequesty, reqAccID)
	assertAccount("rerun ambiguous", sessAmbig, actAmbig, zenAccID)
	assertAccount("rerun auto", sessAuto, nil, zenAccID)
	assertAccount("rerun correct", sessCorrect, nil, anthAccID)
}
