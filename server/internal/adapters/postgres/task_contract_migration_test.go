package postgres_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestSessionTaskContractMigration000049 upgrades a populated database to add
// nullable sessions.task_contract JSONB, and verifies re-running the migration
// is an idempotent no-op that preserves stored contracts.
func TestSessionTaskContractMigration000049(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000049_")); err != nil {
		t.Fatalf("migrate pre-000049: %v", err)
	}

	var userID, machineID, agentID, sessA, sessB int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('contract-owner', 'Contract Owner', 'contract-owner@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind)
		VALUES ($1, 'contract-host', 'machine')
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'codex', 'worker-agent', 'agora')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode)
		VALUES ($1, 'ctra1', 'cli', 'poll')
		RETURNING id
	`, agentID).Scan(&sessA); err != nil {
		t.Fatalf("seed session A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode)
		VALUES ($1, 'ctrb2', 'cli', 'poll')
		RETURNING id
	`, agentID).Scan(&sessB); err != nil {
		t.Fatalf("seed session B: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000049: %v", err)
	}

	sessRepo := postgres.NewSessionRepo(pool)
	gotA, err := sessRepo.GetSessionByID(ctx, sessA)
	if err != nil {
		t.Fatalf("get session A after migration: %v", err)
	}
	if len(gotA.TaskContract) != 0 {
		t.Fatalf("session A task_contract after migration = %s, want empty/NULL", string(gotA.TaskContract))
	}
	gotB, err := sessRepo.GetSessionByID(ctx, sessB)
	if err != nil {
		t.Fatalf("get session B after migration: %v", err)
	}
	if len(gotB.TaskContract) != 0 {
		t.Fatalf("session B task_contract after migration = %s, want empty/NULL", string(gotB.TaskContract))
	}

	contractJSON := []byte(`{"output_schema":{"type":"object","required":["status"],"properties":{"status":{"type":"string"}}}}`)
	if err := sessRepo.SetSessionTaskContract(ctx, sessA, contractJSON); err != nil {
		t.Fatalf("set task_contract on session A: %v", err)
	}

	body, err := fs.ReadFile(migrations.FS, "000049_session_task_contract.sql")
	if err != nil {
		t.Fatalf("read 000049: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000049: %v", err)
	}

	gotAAfter, err := sessRepo.GetSessionByID(ctx, sessA)
	if err != nil {
		t.Fatalf("get session A after re-run: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(gotAAfter.TaskContract, &parsed); err != nil {
		t.Fatalf("unmarshal session A task_contract after re-run: %v (raw=%q)", err, string(gotAAfter.TaskContract))
	}
	if _, ok := parsed["output_schema"]; !ok {
		t.Fatalf("expected output_schema preserved after re-run, got %v", parsed)
	}

	gotBAfter, err := sessRepo.GetSessionByID(ctx, sessB)
	if err != nil {
		t.Fatalf("get session B after re-run: %v", err)
	}
	if len(gotBAfter.TaskContract) != 0 {
		t.Fatalf("session B task_contract after re-run = %s, want empty/NULL", string(gotBAfter.TaskContract))
	}
}
