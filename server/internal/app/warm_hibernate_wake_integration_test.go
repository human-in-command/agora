package app_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestWarmHibernateWakeKeepsSetupAndFallsBackPG17 checks, on real PostgreSQL 17,
// the setup a wake-up resumes and the messages that wake a hibernated session:
//  1. A hibernated session with its tool available wakes on the same tool.
//  2. The same session, with its tool out of credit, wakes on another tool.
//  3. Out of credit with no other tool, the wake is refused and the handoff stays
//     hibernated.
//  4. An agent message that asks the session nothing does not wake it; a human
//     message does.
func TestWarmHibernateWakeKeepsSetupAndFallsBackPG17(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	tx := postgres.NewTxManager(pool)
	bus := &fakeEventBus{}
	eph := postgres.NewEphemeralStore(pool, clk)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)

	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetLogger(logger)
	msgSvc.SetHibernatedHandoffWaker(orchSvc)

	var ownerID, machineID, humanAgentID, claudeAgentID, claudeAccID, claudeInstID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min)
		VALUES ('hib_wake', 'Hibernate Wake', 'hib_wake@example.test', TRUE, TRUE, 45, 50000)
		RETURNING id
	`).Scan(&ownerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hib-wake-host', 'machine', TRUE)
		RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', 'hib_wake', '', $2)
		RETURNING id
	`, machineID, ownerID).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Wake', 'subscription', 'anthropic:hib-wake-sub')
		RETURNING id
	`, ownerID).Scan(&claudeAccID); err != nil {
		t.Fatalf("seed claude account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'claude-code', '1.0.0', $2, 'supported')
		RETURNING id
	`, machineID, claudeAccID).Scan(&claudeInstID); err != nil {
		t.Fatalf("seed claude installation: %v", err)
	}
	var codexAccID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'openai', 'Codex Wake', 'subscription', 'openai:hib-wake-codex')
		RETURNING id
	`, ownerID).Scan(&codexAccID); err != nil {
		t.Fatalf("seed codex account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'codex', '1.0.0', $2, 'supported')
	`, machineID, codexAccID); err != nil {
		t.Fatalf("seed codex installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'hib-wake-worker', 'example/repo')
		RETURNING id
	`, machineID).Scan(&claudeAgentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}

	// seedHibernated creates an ended session with an open thread and a
	// hibernated handoff whose stored setup is claude-code.
	seedHibernated := func(code string) (sessID, threadID, handoffID int64) {
		startedAt := baseNow.Add(-2 * time.Hour)
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason, cwd, installation_id, tool_account_id)
			VALUES ($1, $2, $3, 'claude-code', 'push', $4, $5, $6, 'detached', '/work/example-repo', $7, $8)
			RETURNING id
		`, claudeAgentID, code, "sk-"+code, startedAt, baseNow.Add(-10*time.Minute), baseNow.Add(-10*time.Minute), claudeInstID, claudeAccID).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Wake Thread ' || $1, $2, $3, $4, 'open', $4, 'personal', $5)
			RETURNING id
		`, code, claudeAgentID, sessID, startedAt, ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, threadID, claudeAgentID, sessID, startedAt, humanAgentID); err != nil {
			t.Fatalf("seed participants %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, parameters, handoff_note, trigger_kind, deposited_at
			) VALUES (
				$1, $2, 'hibernated', 'operator', 'hib_wake@agora',
				$3, '{"tool":"claude-code","depth":1}'::jsonb, 'Wake setup test.', 'hibernate', $4
			) RETURNING id
		`, sessID, claudeAgentID, ownerID, baseNow.Add(-10*time.Minute)).Scan(&handoffID); err != nil {
			t.Fatalf("seed hibernated handoff %s: %v", code, err)
		}
		return sessID, threadID, handoffID
	}

	// spawnTool returns the tool of the successor spawned for a handoff, or "".
	spawnTool := func(handoffID int64) string {
		var tool *string
		if err := pool.QueryRow(ctx, `
			SELECT parameters->>'tool' FROM actions
			WHERE type = 'agora/host.session.spawn' AND parameters->>'handoff_id' = $1
			ORDER BY id DESC LIMIT 1
		`, fmt.Sprint(handoffID)).Scan(&tool); err != nil {
			return ""
		}
		if tool == nil {
			return ""
		}
		return *tool
	}
	handoffState := func(handoffID int64) string {
		var state string
		if err := pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, handoffID).Scan(&state); err != nil {
			t.Fatalf("query handoff %d state: %v", handoffID, err)
		}
		return state
	}
	humanPost := func(threadID int64, content string) {
		t.Helper()
		opActor := domain.Actor{Kind: domain.ActorOperator, UserID: ownerID, UserLogin: "hib_wake"}
		if _, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{ThreadID: threadID, Content: content}); err != nil {
			t.Fatalf("human PostMessage: %v", err)
		}
	}

	// 1. The tool is available: the wake resumes the same tool.
	_, thread1, h1 := seedHibernated("hw001")
	humanPost(thread1, "Wake with the tool available.")
	if got := handoffState(h1); got != domain.HandoffStateLaunch {
		t.Fatalf("available tool: handoff state = %q, want launch", got)
	}
	if got := spawnTool(h1); got != "claude-code" {
		t.Fatalf("available tool: successor tool = %q, want claude-code (the stored setup)", got)
	}

	// The claude subscription is now exhausted; codex has room.
	if _, err := pool.Exec(ctx, `
		INSERT INTO quotas (tool_account_id, scope, window_name, utilization, resets_at, measured_at, source, reliability)
		VALUES ($1, '', '5h', 100.0, $2, $3, 'connector', 'official'),
		       ($4, '', '5h', 10.0, $2, $3, 'connector', 'official')
	`, claudeAccID, baseNow.Add(2*time.Hour), baseNow, codexAccID); err != nil {
		t.Fatalf("seed quotas: %v", err)
	}

	// 2. The stored tool is out of credit: the wake falls back to another tool.
	_, thread2, h2 := seedHibernated("hw002")
	humanPost(thread2, "Wake with the tool out of credit.")
	if got := handoffState(h2); got != domain.HandoffStateLaunch {
		t.Fatalf("out of credit: handoff state = %q, want launch", got)
	}
	if got := spawnTool(h2); got != "codex" {
		t.Fatalf("out of credit: successor tool = %q, want codex (the fallback)", got)
	}

	// 4. An agent message that asks nothing does not wake; a human message does.
	_, thread4, h4 := seedHibernated("hw004")
	var otherSessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, cwd, installation_id, tool_account_id)
		VALUES ($1, 'hw04b', 'sk-hw04b', 'claude-code', 'push', $2, $2, '/work/example-repo', $3, $4)
		RETURNING id
	`, claudeAgentID, baseNow.Add(-30*time.Minute), claudeInstID, claudeAccID).Scan(&otherSessID); err != nil {
		t.Fatalf("seed live session: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)
	`, thread4, claudeAgentID, otherSessID, baseNow.Add(-30*time.Minute)); err != nil {
		t.Fatalf("seed live session participant: %v", err)
	}
	otherActor := domain.Actor{
		Kind: domain.ActorSession, UserID: ownerID, MachineID: machineID, MachineName: "hib-wake-host",
		AgentID: claudeAgentID, AgentName: "hib-wake-worker", SessionID: otherSessID,
	}
	note, err := msgSvc.PostMessage(ctx, otherActor, app.PostMessageInput{
		ThreadID: thread4,
		Content:  "Unrelated status note.",
	})
	if err != nil {
		t.Fatalf("agent PostMessage: %v", err)
	}
	if !strings.Contains(note.UnwokenNote, "#hw004") {
		t.Fatalf("unaddressed agent message: unwoken note = %q, want it to name #hw004", note.UnwokenNote)
	}
	if got := handoffState(h4); got != domain.HandoffStateHibernated {
		t.Fatalf("unaddressed agent message: handoff state = %q, want hibernated", got)
	}
	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: ownerID, UserLogin: "hib_wake"}
	human, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{ThreadID: thread4, Content: "A human wakes it."})
	if err != nil || human.UnwokenNote != "" {
		t.Fatalf("human PostMessage: note = %q, err = %v", human.UnwokenNote, err)
	}
	if got := handoffState(h4); got != domain.HandoffStateLaunch {
		t.Fatalf("human message: handoff state = %q, want launch", got)
	}

	// An agent message that addresses the session wakes it and names nobody.
	_, thread5, h5 := seedHibernated("hw005")
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)
	`, thread5, claudeAgentID, otherSessID, baseNow.Add(-30*time.Minute)); err != nil {
		t.Fatalf("seed live session participant: %v", err)
	}
	addressed, err := msgSvc.PostMessage(ctx, otherActor, app.PostMessageInput{
		ThreadID: thread5,
		Content:  "@hib-wake-worker#hw005 your turn.",
	})
	if err != nil || addressed.UnwokenNote != "" {
		t.Fatalf("addressed PostMessage: note = %q, err = %v", addressed.UnwokenNote, err)
	}
	if got := handoffState(h5); got != domain.HandoffStateLaunch {
		t.Fatalf("addressed agent message: handoff state = %q, want launch", got)
	}

	// 3. Out of credit with no other tool: the wake is refused, the handoff stays hibernated.
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'suspended', 'confirmed', 'hib_wake')
	`, codexAccID); err != nil {
		t.Fatalf("suspend codex account: %v", err)
	}
	_, thread3, h3 := seedHibernated("hw003")
	humanPost(thread3, "Wake with no tool left.")
	if got := handoffState(h3); got != domain.HandoffStateHibernated {
		t.Fatalf("no tool with credit: handoff state = %q, want hibernated", got)
	}
	if got := spawnTool(h3); got != "" {
		t.Fatalf("no tool with credit: a successor was spawned on %q", got)
	}
}
