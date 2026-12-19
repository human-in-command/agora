package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"odea/server/internal/adapters/postgres"
	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// TestWarmHibernateLifecycleAndAtomicWakePG17 exercises the full three-step
// warm hibernation lifecycle on real PostgreSQL 17:
//  1. RunWarmHibernateTick triggers a 'hibernate' handoff for an idle session
//     above the fill-gauge floor.
//  2. DepositHandoffNote transitions it to 'hibernated', preserves the note
//     and open threads, and terminates the source session without spawning a
//     successor.
//  3. CountWakeupRecipients counts the hibernated handoff so scheduled wakeups
//     do not stop with missing_recipient.
//  4. Concurrent real messages wake the hibernated handoff atomically with
//     exactly one session.spawn action (zero double-spawns).
//  5. A due scheduled wakeup also wakes a hibernated handoff.
//  6. Suspended-tool, ZDR, and unapproved-repository policy re-checks at wake
//     time refuse the spawn and leave the handoff in 'hibernated'.
func TestWarmHibernateLifecycleAndAtomicWakePG17(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	tx := postgres.NewTxManager(pool)
	bus := &fakeEventBus{}
	eph := postgres.NewEphemeralStore(pool, clk)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool).WithClock(clk)
	workerRepo := postgres.NewWorkerRepo(pool)

	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetLogger(logger)
	msgSvc.SetHibernatedHandoffWaker(orchSvc)

	workerCfg := app.DefaultWorkerConfig()
	workerCfg.Location = time.UTC
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, workerCfg)
	workerSvc.SetWarmHibernateOrchestrator(orchSvc)

	// 1. Seed owner with warm_hibernate_enabled = TRUE, machine, tool account, installation, and approved repo.
	var ownerID, machineID, humanAgentID, agentID, toolAccountID, instID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (
			login, display_name, email, platform_admin,
			warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min
		) VALUES ('hib_op', 'Hibernate Operator', 'hib_op@example.test', TRUE, TRUE, 45, 50000)
		RETURNING id
	`).Scan(&ownerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hib-host', 'machine', TRUE)
		RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', 'hib_op', '', $2)
		RETURNING id
	`, machineID, ownerID).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Sub', 'subscription', 'anthropic:hib-sub')
		RETURNING id
	`, ownerID).Scan(&toolAccountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'claude-code', '1.0.0', $2, 'supported')
		RETURNING id
	`, machineID, toolAccountID).Scan(&instID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'hib-worker', 'example/repo')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}

	// Helper to seed an Odea-launched session with an open thread.
	seedLaunchedSession := func(code, sessionKey, cwd string, startedAt time.Time) (sessID, threadID int64) {
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, cwd, installation_id, tool_account_id, deliverer)
			VALUES ($1, $2, $3, 'claude-code', 'push', $4, $5, $6, $7, $8, 'connector')
			RETURNING id
		`, agentID, code, sessionKey, startedAt, baseNow, cwd, instID, toolAccountID).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		resJSON, _ := json.Marshal(map[string]any{"session_id": sessionKey})
		paramsJSON, _ := json.Marshal(map[string]any{"machine_id": machineID, "tool": "claude-code"})
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (
				type, target_installation_id, target_tool_account_id,
				requester_kind, requester_handle, depth, state, parameters, result, requested_at, finished_at
			) VALUES ('odea/host.session.spawn', $1, $2, 'operator', 'hib_op@agora', 1, 'done', $3, $4, $5, $5)
		`, instID, toolAccountID, paramsJSON, resJSON, startedAt); err != nil {
			t.Fatalf("seed spawn action for %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Hibernate Thread ' || $1, $2, $3, $4, 'open', $4, 'personal', $5)
			RETURNING id
		`, code, agentID, sessID, startedAt, ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread for %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, threadID, agentID, sessID, startedAt, humanAgentID); err != nil {
			t.Fatalf("seed thread_participants for %s: %v", code, err)
		}
		return sessID, threadID
	}

	// Session 1: idle for 50m with reliable fill gauge at 80000 >= 50000.
	sess1ID, thread1ID := seedLaunchedSession("hb001", "sk-hb001", "/work/example-repo", baseNow.Add(-50*time.Minute))
	if _, err := pool.Exec(ctx, `
		INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at)
		VALUES ($1, 80000, 200000, 'fill', 'ok', $2)
	`, sess1ID, baseNow.Add(-5*time.Minute)); err != nil {
		t.Fatalf("seed session_metrics: %v", err)
	}

	// Step 1: RunWarmHibernateTick triggers a 'hibernate' handoff.
	triggered, err := workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick: %v", err)
	}
	if triggered != 1 {
		t.Fatalf("RunWarmHibernateTick triggered = %d, want 1", triggered)
	}

	var h1ID int64
	var h1State, h1Trigger string
	if err := pool.QueryRow(ctx, `
		SELECT id, state, trigger_kind
		FROM handoffs
		WHERE session_id = $1
		ORDER BY id DESC LIMIT 1
	`, sess1ID).Scan(&h1ID, &h1State, &h1Trigger); err != nil {
		t.Fatalf("query hibernate handoff: %v", err)
	}
	if h1State != domain.HandoffStateNote || h1Trigger != domain.HandoffTriggerHibernate {
		t.Fatalf("handoff = (state=%q, trigger=%q), want (handoff_note, hibernate)", h1State, h1Trigger)
	}

	// Step 2: DepositHandoffNote transitions to 'hibernated' and terminates source without launching a successor.
	sess1Actor := domain.Actor{
		Kind:        domain.ActorSession,
		UserID:      ownerID,
		MachineID:   machineID,
		MachineName: "hib-host",
		AgentID:     agentID,
		AgentName:   "hib-worker",
		SessionID:   sess1ID,
	}
	depHandoff, depAct, err := orchSvc.DepositHandoffNote(ctx, sess1Actor, sess1ID, "Preserved warm state for thread 1.")
	if err != nil {
		t.Fatalf("DepositHandoffNote: %v", err)
	}
	if depHandoff.State != domain.HandoffStateHibernated {
		t.Fatalf("deposited handoff state = %q, want hibernated", depHandoff.State)
	}
	if depHandoff.DueAt != nil {
		t.Fatalf("hibernated handoff must have nil due_at, got %v", depHandoff.DueAt)
	}
	if depHandoff.HandoffNote != "Preserved warm state for thread 1." {
		t.Fatalf("hibernated handoff note = %q", depHandoff.HandoffNote)
	}
	if depAct.Type != domain.ActionTypeSessionTerminate {
		t.Fatalf("DepositHandoffNote action type = %q, want %q", depAct.Type, domain.ActionTypeSessionTerminate)
	}
	var spawnCountAfterDeposit int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM actions
		WHERE type = 'odea/host.session.spawn'
		  AND parameters->>'handoff_id' = $1
	`, fmt.Sprint(h1ID)).Scan(&spawnCountAfterDeposit); err != nil {
		t.Fatalf("count spawn actions after deposit: %v", err)
	}
	if spawnCountAfterDeposit != 0 {
		t.Fatalf("spawn actions after hibernate deposit = %d, want 0", spawnCountAfterDeposit)
	}

	// Simulate source session closing after terminate.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $1, end_reason = 'detached' WHERE id = $2`, baseNow, sess1ID); err != nil {
		t.Fatalf("end sess1: %v", err)
	}

	// Step 3a: CountWakeupRecipients must count the hibernated handoff even though sess1 ended.
	recipients, err := workerRepo.CountWakeupRecipients(ctx, thread1ID)
	if err != nil {
		t.Fatalf("CountWakeupRecipients: %v", err)
	}
	if recipients != 1 {
		t.Fatalf("CountWakeupRecipients = %d, want 1 for hibernated handoff", recipients)
	}

	// Step 3b: Concurrent real messages in thread1 must wake atomically with ZERO double-spawns.
	opActor := domain.Actor{
		Kind:      domain.ActorOperator,
		UserID:    ownerID,
		UserLogin: "hib_op",
	}
	const burst = 5
	var wg sync.WaitGroup
	errs := make([]error, burst)
	for i := 0; i < burst; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{
				ThreadID: thread1ID,
				Content:  fmt.Sprintf("Wake up burst message #%d", i+1),
			})
		}()
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("concurrent PostMessage #%d failed: %v", i+1, e)
		}
	}

	var wokenState string
	var wokenActionID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, h1ID).Scan(&wokenState, &wokenActionID); err != nil {
		t.Fatalf("query woken handoff: %v", err)
	}
	if wokenState != domain.HandoffStateLaunch || wokenActionID == nil || *wokenActionID <= 0 {
		t.Fatalf("after burst: state=%q action_id=%v, want launch with valid action_id", wokenState, wokenActionID)
	}
	var spawnCountAfterBurst int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM actions
		WHERE type = 'odea/host.session.spawn'
		  AND parameters->>'handoff_id' = $1
	`, fmt.Sprint(h1ID)).Scan(&spawnCountAfterBurst); err != nil {
		t.Fatalf("count spawn actions after burst: %v", err)
	}
	if spawnCountAfterBurst != 1 {
		t.Fatalf("spawn actions after concurrent burst = %d, want exactly 1", spawnCountAfterBurst)
	}

	// Step 3c: Scheduled odea wake wakes a hibernated handoff instead of stopping with missing_recipient.
	sess2ID, thread2ID := seedLaunchedSession("hb002", "sk-hb002", "/work/example-repo", baseNow.Add(-60*time.Minute))
	if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $1, end_reason = 'detached' WHERE id = $2`, baseNow.Add(-10*time.Minute), sess2ID); err != nil {
		t.Fatalf("end sess2: %v", err)
	}
	var h2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, parameters, handoff_note, trigger_kind, deposited_at
		) VALUES (
			$1, $2, 'hibernated', 'operator', 'hib_op@agora',
			$3, '{"tool":"claude-code","depth":1}'::jsonb, 'Wake me on cron.', 'hibernate', $4
		) RETURNING id
	`, sess2ID, agentID, ownerID, baseNow.Add(-10*time.Minute)).Scan(&h2ID); err != nil {
		t.Fatalf("seed hibernated handoff 2: %v", err)
	}
	var wakeupID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO wakeups (
			thread_id, number, body, first_fire_at, ends_at, next_fire_at,
			set_by_agent, set_by_session, state
		) VALUES ($1, 1, 'Check progress', $2, $3, $2, $4, $5, 'active')
		RETURNING id
	`, thread2ID, baseNow.Add(-1*time.Minute), baseNow.Add(1*time.Hour), agentID, sess2ID).Scan(&wakeupID); err != nil {
		t.Fatalf("seed due wakeup: %v", err)
	}

	wakeEffects, err := workerSvc.RunWakeupsTick(ctx)
	if err != nil {
		t.Fatalf("RunWakeupsTick: %v", err)
	}
	if wakeEffects != 1 {
		t.Fatalf("RunWakeupsTick effects = %d, want 1", wakeEffects)
	}
	var wkState string
	var wkEndReason *string
	if err := pool.QueryRow(ctx, `SELECT state, end_reason FROM wakeups WHERE id = $1`, wakeupID).Scan(&wkState, &wkEndReason); err != nil {
		t.Fatalf("query wakeup state: %v", err)
	}
	if wkState != domain.WakeupStateDone {
		t.Fatalf("wakeup state = %q (reason=%v), want done (not stopped/missing_recipient)", wkState, wkEndReason)
	}
	var h2State string
	var h2ActionID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, h2ID).Scan(&h2State, &h2ActionID); err != nil {
		t.Fatalf("query h2 after wakeup: %v", err)
	}
	if h2State != domain.HandoffStateLaunch || h2ActionID == nil || *h2ActionID <= 0 {
		t.Fatalf("h2 after scheduled wakeup: state=%q action_id=%v, want launch with action_id", h2State, h2ActionID)
	}

	// Step 3d: Policy re-checks at wake time refuse spawn and keep handoff 'hibernated'.
	// (i) Suspended tool account.
	sess3ID, thread3ID := seedLaunchedSession("hb003", "sk-hb003", "/work/example-repo", baseNow.Add(-60*time.Minute))
	if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $1, end_reason = 'detached' WHERE id = $2`, baseNow.Add(-5*time.Minute), sess3ID); err != nil {
		t.Fatalf("end sess3: %v", err)
	}
	var h3ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, parameters, handoff_note, trigger_kind, deposited_at
		) VALUES (
			$1, $2, 'hibernated', 'operator', 'hib_op@agora',
			$3, '{"tool":"claude-code","depth":1}'::jsonb, 'Suspended test.', 'hibernate', $4
		) RETURNING id
	`, sess3ID, agentID, ownerID, baseNow.Add(-5*time.Minute)).Scan(&h3ID); err != nil {
		t.Fatalf("seed hibernated handoff 3: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'suspended', 'confirmed', 'hib_op')
	`, toolAccountID); err != nil {
		t.Fatalf("suspend tool account: %v", err)
	}
	if _, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{
		ThreadID: thread3ID,
		Content:  "Message while tool account is suspended.",
	}); err != nil {
		t.Fatalf("PostMessage during suspension: %v", err)
	}
	var h3State string
	if err := pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, h3ID).Scan(&h3State); err != nil {
		t.Fatalf("query h3 state: %v", err)
	}
	if h3State != domain.HandoffStateHibernated {
		t.Fatalf("h3 state with suspended tool = %q, want hibernated", h3State)
	}
	// Lift suspension for the remaining checks.
	if _, err := pool.Exec(ctx, `DELETE FROM tool_account_choices WHERE tool_account_id = $1 AND kind = 'suspended'`, toolAccountID); err != nil {
		t.Fatalf("unsuspend tool account: %v", err)
	}

	// (ii) ZDR refusal at wake time: unmarked tool (codex) on a client_zdr=TRUE project.
	var privRepoID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, client_zdr, no_supervised)
		VALUES ($1, 'private-app', 'private-app', TRUE, FALSE)
		RETURNING id
	`, ownerID).Scan(&privRepoID); err != nil {
		t.Fatalf("seed client_zdr repository: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repository_presences (repository_id, machine_id, path, updated_by)
		VALUES ($1, $2, '/work/private-app', 'hib_op')
	`, privRepoID, machineID); err != nil {
		t.Fatalf("seed client_zdr repository presence: %v", err)
	}
	var codexAccID, codexInstID, codexAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'openai', 'Codex Sub', 'subscription', 'openai:hib-codex')
		RETURNING id
	`, ownerID).Scan(&codexAccID); err != nil {
		t.Fatalf("seed codex account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'codex', '1.0.0', $2, 'supported')
		RETURNING id
	`, machineID, codexAccID).Scan(&codexInstID); err != nil {
		t.Fatalf("seed codex installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'codex', 'hib-codex', 'private/app')
		RETURNING id
	`, machineID).Scan(&codexAgentID); err != nil {
		t.Fatalf("seed codex agent: %v", err)
	}
	var sess4ID, thread4ID, h4ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason, cwd, installation_id, tool_account_id, deliverer)
		VALUES ($1, 'hb004', 'sk-hb004', 'codex', 'push', $2, $2, $3, 'detached', '/work/private-app', $4, $5, 'connector')
		RETURNING id
	`, codexAgentID, baseNow.Add(-60*time.Minute), baseNow.Add(-5*time.Minute), codexInstID, codexAccID).Scan(&sess4ID); err != nil {
		t.Fatalf("seed sess4: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('ZDR Thread', $1, $2, $3, 'open', $3, 'personal', $4)
		RETURNING id
	`, codexAgentID, sess4ID, baseNow.Add(-60*time.Minute), ownerID).Scan(&thread4ID); err != nil {
		t.Fatalf("seed thread4: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
	`, thread4ID, codexAgentID, sess4ID, baseNow.Add(-60*time.Minute), humanAgentID); err != nil {
		t.Fatalf("seed thread4 participants: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, parameters, handoff_note, trigger_kind, deposited_at
		) VALUES (
			$1, $2, 'hibernated', 'operator', 'hib_op@agora',
			$3, '{"tool":"codex","depth":1}'::jsonb, 'ZDR test.', 'hibernate', $4
		) RETURNING id
	`, sess4ID, codexAgentID, ownerID, baseNow.Add(-5*time.Minute)).Scan(&h4ID); err != nil {
		t.Fatalf("seed h4: %v", err)
	}
	// The claude account is suspended too: with the project's ZDR rule refusing
	// the stored codex setup, no alternative remains, so the wake-up is refused.
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'suspended', 'confirmed', 'hib_op')
	`, toolAccountID); err != nil {
		t.Fatalf("suspend claude account for ZDR step: %v", err)
	}
	if _, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{
		ThreadID: thread4ID,
		Content:  "Message on ZDR-protected repo for non-ZDR codex.",
	}); err != nil {
		t.Fatalf("PostMessage on ZDR thread: %v", err)
	}
	var h4State string
	if err := pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, h4ID).Scan(&h4State); err != nil {
		t.Fatalf("query h4 state: %v", err)
	}
	if h4State != domain.HandoffStateHibernated {
		t.Fatalf("h4 state under ZDR refusal = %q, want hibernated", h4State)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM tool_account_choices WHERE tool_account_id = $1 AND kind = 'suspended'`, toolAccountID); err != nil {
		t.Fatalf("unsuspend claude account after ZDR step: %v", err)
	}

	// (iii) Unapproved repository refusal at wake time: /work/unapproved-repo is explicitly excluded.
	if _, err := pool.Exec(ctx, `
		INSERT INTO inventory_choices (machine_id, kind, key, state, decided_by)
		VALUES ($1, 'repository', '/work/unapproved-repo', 'excluded', 'hib_op')
	`, machineID); err != nil {
		t.Fatalf("seed repository inventory choice: %v", err)
	}
	sess5ID, thread5ID := seedLaunchedSession("hb005", "sk-hb005", "/work/unapproved-repo", baseNow.Add(-60*time.Minute))
	if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $1, end_reason = 'detached' WHERE id = $2`, baseNow.Add(-5*time.Minute), sess5ID); err != nil {
		t.Fatalf("end sess5: %v", err)
	}
	var h5ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, parameters, handoff_note, trigger_kind, deposited_at
		) VALUES (
			$1, $2, 'hibernated', 'operator', 'hib_op@agora',
			$3, '{"tool":"claude-code","depth":1}'::jsonb, 'Repo approval test.', 'hibernate', $4
		) RETURNING id
	`, sess5ID, agentID, ownerID, baseNow.Add(-5*time.Minute)).Scan(&h5ID); err != nil {
		t.Fatalf("seed h5: %v", err)
	}
	if _, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{
		ThreadID: thread5ID,
		Content:  "Message on unapproved repo.",
	}); err != nil {
		t.Fatalf("PostMessage on unapproved repo thread: %v", err)
	}
	var h5State string
	if err := pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, h5ID).Scan(&h5State); err != nil {
		t.Fatalf("query h5 state: %v", err)
	}
	if h5State != domain.HandoffStateHibernated {
		t.Fatalf("h5 state with unapproved repository = %q, want hibernated", h5State)
	}
}

// TestWarmHibernateCloseAndExpiryPreserveParticipationAndPreventSelfWakePG17
// verifies on real PostgreSQL 17:
//  1. DepositHandoffNote(hibernate) -> CloseSession(..., "detached") and
//     WorkerRepo.RemoveExpiredSessionFromThreads are no-ops on open threads:
//     thread_participants, creator metadata, and fixed mandates stay intact,
//     and no 'removed'/'left' system messages are posted.
//  2. A message authored by the hibernating session itself (e.g. during
//     shutdown) does NOT wake its own hibernated handoff (excludeSessionID).
//  3. A message from a third party (operator) atomically wakes the hibernated
//     handoff with exactly one spawn action.
//  4. Cooldown and circuit-breaker in ListWarmHibernateCandidates +
//     EvaluateWarmHibernate stop repeated 15-minute retry loops after an
//     abandoned trigger_kind = 'hibernate' handoff.
func TestWarmHibernateCloseAndExpiryPreserveParticipationAndPreventSelfWakePG17(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 13, 19, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	tx := postgres.NewTxManager(pool)
	bus := &fakeEventBus{}
	eph := postgres.NewEphemeralStore(pool, clk)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool).WithClock(clk)
	workerRepo := postgres.NewWorkerRepo(pool)

	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetLogger(logger)
	msgSvc.SetHibernatedHandoffWaker(orchSvc)

	workerCfg := app.DefaultWorkerConfig()
	workerCfg.Location = time.UTC
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, workerCfg)
	workerSvc.SetWarmHibernateOrchestrator(orchSvc)

	var ownerID, machineID, humanAgentID, agentID, toolAccountID, instID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (
			login, display_name, email, platform_admin,
			warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min
		) VALUES ('hib_guard', 'Hibernate Guard', 'hib_guard@example.test', TRUE, TRUE, 45, 50000)
		RETURNING id
	`).Scan(&ownerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hib-guard-host', 'machine', TRUE)
		RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', 'hib_guard', '', $2)
		RETURNING id
	`, machineID, ownerID).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Sub', 'subscription', 'anthropic:hib-guard-sub')
		RETURNING id
	`, ownerID).Scan(&toolAccountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'claude-code', '1.0.0', $2, 'supported')
		RETURNING id
	`, machineID, toolAccountID).Scan(&instID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'hib-guard-worker', 'example/repo')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}

	seedSession := func(code, sessionKey string, startedAt time.Time) (sessID, threadID int64) {
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, cwd, installation_id, tool_account_id, deliverer)
			VALUES ($1, $2, $3, 'claude-code', 'push', $4, $5, '/work/example-repo', $6, $7, 'connector')
			RETURNING id
		`, agentID, code, sessionKey, startedAt, baseNow, instID, toolAccountID).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		resJSON, _ := json.Marshal(map[string]any{"session_id": sessionKey})
		paramsJSON, _ := json.Marshal(map[string]any{"machine_id": machineID, "tool": "claude-code"})
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (
				type, target_installation_id, target_tool_account_id,
				requester_kind, requester_handle, depth, state, parameters, result, requested_at, finished_at
			) VALUES ('odea/host.session.spawn', $1, $2, 'operator', 'hib_guard@agora', 1, 'done', $3, $4, $5, $5)
		`, instID, toolAccountID, paramsJSON, resJSON, startedAt); err != nil {
			t.Fatalf("seed spawn action for %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (
				subject, created_by, created_session, created_at, state, last_activity_at,
				scope, owner_user_id, mandate_mode, mandate_holder, mandate_since, mandate_session
			) VALUES (
				'Guard Thread ' || $1, $2, $3, $4, 'open', $4,
				'personal', $5, 'fixed', $2, $4, $3
			) RETURNING id
		`, code, agentID, sessID, startedAt, ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread for %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, threadID, agentID, sessID, startedAt, humanAgentID); err != nil {
			t.Fatalf("seed thread_participants for %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at)
			VALUES ($1, 80000, 200000, 'fill', 'ok', $2)
		`, sessID, baseNow.Add(-5*time.Minute)); err != nil {
			t.Fatalf("seed session_metrics for %s: %v", code, err)
		}
		return sessID, threadID
	}

	sessID, threadID := seedSession("hg001", "sk-hg001", baseNow.Add(-60*time.Minute))

	// 1. Trigger warm hibernation and deposit handoff note.
	triggered, err := workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick: %v", err)
	}
	if triggered != 1 {
		t.Fatalf("RunWarmHibernateTick triggered = %d, want 1", triggered)
	}

	sessActor := domain.Actor{
		Kind:        domain.ActorSession,
		UserID:      ownerID,
		MachineID:   machineID,
		MachineName: "hib-guard-host",
		AgentID:     agentID,
		AgentName:   "hib-guard-worker",
		SessionID:   sessID,
	}
	depHandoff, _, err := orchSvc.DepositHandoffNote(ctx, sessActor, sessID, "Warm handoff note before detach.")
	if err != nil {
		t.Fatalf("DepositHandoffNote: %v", err)
	}
	if depHandoff.State != domain.HandoffStateHibernated {
		t.Fatalf("deposited state = %q, want hibernated", depHandoff.State)
	}

	// 2. Author session posts a parting message while shutting down -> must NOT self-wake.
	if _, err := msgSvc.PostMessage(ctx, sessActor, app.PostMessageInput{
		ThreadID: threadID,
		Content:  "Signing off into warm hibernation.",
	}); err != nil {
		t.Fatalf("author PostMessage: %v", err)
	}
	var stateAfterSelfMsg string
	if err := pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, depHandoff.ID).Scan(&stateAfterSelfMsg); err != nil {
		t.Fatalf("query handoff after self message: %v", err)
	}
	if stateAfterSelfMsg != domain.HandoffStateHibernated {
		t.Fatalf("self-wake occurred: handoff state = %q, want hibernated", stateAfterSelfMsg)
	}
	var spawnCountAfterSelfMsg int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM actions
		WHERE type = 'odea/host.session.spawn'
		  AND parameters->>'handoff_id' = $1
	`, fmt.Sprint(depHandoff.ID)).Scan(&spawnCountAfterSelfMsg); err != nil {
		t.Fatalf("count spawns after self message: %v", err)
	}
	if spawnCountAfterSelfMsg != 0 {
		t.Fatalf("spawn count after self message = %d, want 0", spawnCountAfterSelfMsg)
	}

	// 3. CloseSession(..., SessionEndSessionLeft) and RemoveExpiredSessionFromThreads must
	// preserve thread_participants, creator, and fixed mandate intact.
	if _, err := sessRepo.CloseSession(ctx, sessID, apiv3.SessionEndSessionLeft, baseNow); err != nil {
		t.Fatalf("CloseSession(session_left): %v", err)
	}
	expiredRemoved, err := workerRepo.RemoveExpiredSessionFromThreads(ctx, ports.WorkerExpiredSession{
		SessionID:   sessID,
		AgentID:     agentID,
		AgentName:   "hib-guard-worker",
		MachineName: "hib-guard-host",
		Code:        "hg001",
	}, baseNow)
	if err != nil {
		t.Fatalf("RemoveExpiredSessionFromThreads: %v", err)
	}
	if len(expiredRemoved) != 0 {
		t.Fatalf("RemoveExpiredSessionFromThreads returned %v, want empty slice", expiredRemoved)
	}

	var partRole string
	if err := pool.QueryRow(ctx, `
		SELECT role FROM thread_participants
		WHERE thread_id = $1 AND session_id = $2
	`, threadID, sessID).Scan(&partRole); err != nil {
		t.Fatalf("hibernated session participant was removed: %v", err)
	}
	if partRole != "creator" {
		t.Fatalf("participant role = %q, want creator", partRole)
	}
	var createdSession, mandateSession *int64
	var mandateMode string
	if err := pool.QueryRow(ctx, `
		SELECT created_session, mandate_mode, mandate_session
		FROM threads WHERE id = $1
	`, threadID).Scan(&createdSession, &mandateMode, &mandateSession); err != nil {
		t.Fatalf("query thread metadata: %v", err)
	}
	if createdSession == nil || *createdSession != sessID {
		t.Fatalf("created_session = %v, want %d", createdSession, sessID)
	}
	if mandateMode != "fixed" || mandateSession == nil || *mandateSession != sessID {
		t.Fatalf("mandate = (mode=%q, session=%v), want (fixed, %d)", mandateMode, mandateSession, sessID)
	}
	var removedSysMsgs int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event IN ('removed', 'left')
	`, threadID).Scan(&removedSysMsgs); err != nil {
		t.Fatalf("count removed/left system messages: %v", err)
	}
	if removedSysMsgs != 0 {
		t.Fatalf("removed/left system messages = %d, want 0", removedSysMsgs)
	}

	// 4. Third-party message from operator wakes the hibernated handoff atomically.
	opActor := domain.Actor{
		Kind:      domain.ActorOperator,
		UserID:    ownerID,
		UserLogin: "hib_guard",
	}
	if _, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{
		ThreadID: threadID,
		Content:  "New work arrived — please wake up.",
	}); err != nil {
		t.Fatalf("third-party PostMessage: %v", err)
	}
	var wokenState string
	var wokenActionID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, depHandoff.ID).Scan(&wokenState, &wokenActionID); err != nil {
		t.Fatalf("query handoff after third-party message: %v", err)
	}
	if wokenState != domain.HandoffStateLaunch || wokenActionID == nil || *wokenActionID <= 0 {
		t.Fatalf("after third-party message: state=%q action_id=%v, want launch with valid action_id", wokenState, wokenActionID)
	}
	var spawnCountAfterThirdParty int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM actions
		WHERE type = 'odea/host.session.spawn'
		  AND parameters->>'handoff_id' = $1
	`, fmt.Sprint(depHandoff.ID)).Scan(&spawnCountAfterThirdParty); err != nil {
		t.Fatalf("count spawns after third-party message: %v", err)
	}
	if spawnCountAfterThirdParty != 1 {
		t.Fatalf("spawn count after third-party message = %d, want 1", spawnCountAfterThirdParty)
	}

	// 5. Cooldown and circuit-breaker after abandoned trigger_kind = 'hibernate' handoffs.
	sess2ID, _ := seedSession("hg002", "sk-hg002", baseNow.Add(-90*time.Minute))
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, trigger_kind, requested_at, abandoned_at, reason
		) VALUES ($1, $2, 'abandoned', 'operator', 'hib_guard@agora', $3, 'hibernate', $4, $5, 'timed out')
	`, sess2ID, agentID, ownerID, baseNow.Add(-30*time.Minute), baseNow.Add(-15*time.Minute)); err != nil {
		t.Fatalf("seed abandoned hibernate handoff: %v", err)
	}
	// Still inside 1h cooldown (only 15m elapsed) -> 0 triggered.
	triggered, err = workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick during cooldown: %v", err)
	}
	if triggered != 0 {
		t.Fatalf("RunWarmHibernateTick during cooldown triggered = %d, want 0", triggered)
	}

	// Advance clock by 50m (65m since abandon > 1h) -> 1 retry allowed.
	clk.Advance(50 * time.Minute)
	triggered, err = workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick after cooldown: %v", err)
	}
	if triggered != 1 {
		t.Fatalf("RunWarmHibernateTick after cooldown triggered = %d, want 1", triggered)
	}

	// Abandon the second attempt (total = 2) and advance clock by 2h -> circuit-breaker trips.
	if _, err := pool.Exec(ctx, `
		UPDATE handoffs
		SET state = 'abandoned', due_at = NULL, abandoned_at = $2, reason = 'timed out again'
		WHERE session_id = $1 AND state = 'handoff_note'
	`, sess2ID, clk.Now().UTC()); err != nil {
		t.Fatalf("abandon second hibernate handoff: %v", err)
	}
	clk.Advance(2 * time.Hour)
	triggered, err = workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick after breaker tripped: %v", err)
	}
	if triggered != 0 {
		t.Fatalf("RunWarmHibernateTick after breaker tripped triggered = %d, want 0", triggered)
	}
}

// TestWarmHibernateAttachSpawnBatchCapAndStageLinesPG17 verifies three
// production invariants on real PostgreSQL 17:
//  1. Sessions linked through AttachSessionToSpawnAction (numeric
//     result.session_id + sessions.spawn_action_id) are recognized as
//     launched_by_agora by ListWarmHibernateCandidates.
//  2. RunWarmHibernateTick respects DefaultWarmHibernateBatchLimit (3 per tick)
//     so a backlog wave smooths across consecutive ticks.
//  3. Unified passive handoff lifecycle system lines (note_deposited +
//     launch_requested) are posted in open threads for both warm hibernation
//     and classic handoffs without updating threads.last_activity_at and without
//     waking other agents (FetchUndeliveredItems stays empty).
func TestWarmHibernateAttachSpawnBatchCapAndStageLinesPG17(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	tx := postgres.NewTxManager(pool)
	bus := &fakeEventBus{}
	eph := postgres.NewEphemeralStore(pool, clk)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool).WithClock(clk)
	workerRepo := postgres.NewWorkerRepo(pool)

	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetLogger(logger)
	msgSvc.SetHibernatedHandoffWaker(orchSvc)

	workerCfg := app.DefaultWorkerConfig()
	workerCfg.Location = time.UTC
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, workerCfg)
	workerSvc.SetWarmHibernateOrchestrator(orchSvc)

	var ownerID, machineID, humanAgentID, agentID, observerAgentID, observerSessID, toolAccountID, instID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (
			login, display_name, email, platform_admin,
			warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min
		) VALUES ('hib_batch', 'Batch Operator', 'hib_batch@example.test', TRUE, TRUE, 45, 50000)
		RETURNING id
	`).Scan(&ownerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'batch-host', 'machine', TRUE)
		RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', 'hib_batch', '', $2)
		RETURNING id
	`, machineID, ownerID).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Sub', 'subscription', 'anthropic:batch-sub')
		RETURNING id
	`, ownerID).Scan(&toolAccountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'claude-code', '1.0.0', $2, 'supported')
		RETURNING id
	`, machineID, toolAccountID).Scan(&instID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'batch-worker', 'example/repo')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'batch-observer', 'example/repo')
		RETURNING id
	`, machineID).Scan(&observerAgentID); err != nil {
		t.Fatalf("seed observer agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, cwd, installation_id, tool_account_id, deliverer)
		VALUES ($1, 'obs01', 'sk-obs01', 'claude-code', 'push', $2, $3, '/work/example-repo', $4, $5, 'connector')
		RETURNING id
	`, observerAgentID, baseNow.Add(-2*time.Hour), baseNow, instID, toolAccountID).Scan(&observerSessID); err != nil {
		t.Fatalf("seed observer session: %v", err)
	}

	seedAttachedSession := func(i int) (sessID, threadID int64) {
		code := fmt.Sprintf("ba%03d", i)
		skey := fmt.Sprintf("claude-1799000-%d", i)
		startedAt := baseNow.Add(-90 * time.Minute)
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, started_at, last_seen_at, cwd, installation_id, tool_account_id, deliverer)
			VALUES ($1, $2, $3, $4, 'claude-code', 'push', $5, $6, '/work/example-repo', $7, $8, 'connector')
			RETURNING id
		`, agentID, code, fmt.Sprintf("Worker %d", i), skey, startedAt, baseNow, instID, toolAccountID).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		var spawnActID int64
		paramsJSON, _ := json.Marshal(map[string]any{"machine_id": machineID, "tool": "claude-code"})
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (
				type, target_installation_id, target_tool_account_id,
				requester_kind, requester_handle, depth, state, parameters, requested_at, finished_at
			) VALUES ('odea/host.session.spawn', $1, $2, 'operator', 'hib_batch@agora', 1, 'done', $3, $4, $4)
			RETURNING id
		`, instID, toolAccountID, paramsJSON, startedAt).Scan(&spawnActID); err != nil {
			t.Fatalf("seed spawn action for %s: %v", code, err)
		}
		attached, err := orchRepo.AttachSessionToSpawnAction(ctx, spawnActID, sessID)
		if err != nil || !attached {
			t.Fatalf("AttachSessionToSpawnAction(%d, %d): attached=%v err=%v", spawnActID, sessID, attached, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at)
			VALUES ($1, 120000, 200000, 'fill', 'ok', $2)
		`, sessID, baseNow.Add(-5*time.Minute)); err != nil {
			t.Fatalf("seed metrics for %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Batch Thread ' || $1, $2, $3, $4, 'open', $4, 'personal', $5)
			RETURNING id
		`, code, agentID, sessID, startedAt, ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread for %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4), ($1, $6, $7, 'member', $4)
		`, threadID, agentID, sessID, startedAt, humanAgentID, observerAgentID, observerSessID); err != nil {
			t.Fatalf("seed participants for %s: %v", code, err)
		}
		return sessID, threadID
	}

	sessIDs := make([]int64, 5)
	threadIDs := make([]int64, 5)
	for i := 0; i < 5; i++ {
		sessIDs[i], threadIDs[i] = seedAttachedSession(i + 1)
	}

	// Tick 1: capped at DefaultWarmHibernateBatchLimit (3).
	n1, err := workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick #1: %v", err)
	}
	if n1 != app.DefaultWarmHibernateBatchLimit {
		t.Fatalf("tick #1 triggered = %d, want %d", n1, app.DefaultWarmHibernateBatchLimit)
	}

	// Tick 2: picks up the remaining 2 idle sessions.
	n2, err := workerSvc.RunWarmHibernateTick(ctx)
	if err != nil {
		t.Fatalf("RunWarmHibernateTick #2: %v", err)
	}
	if n2 != 2 {
		t.Fatalf("tick #2 triggered = %d, want 2", n2)
	}

	// Hibernate Stage 1: DepositHandoffNote posts note_deposited (hibernated=true)
	// without touching threads.last_activity_at and without waking observerSessID.
	var activityBefore time.Time
	if err := pool.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, threadIDs[0]).Scan(&activityBefore); err != nil {
		t.Fatalf("query thread activity before deposit: %v", err)
	}
	sess1Actor := domain.Actor{
		Kind: domain.ActorSession, UserID: ownerID, MachineID: machineID,
		MachineName: "batch-host", AgentID: agentID, AgentName: "batch-worker", SessionID: sessIDs[0],
	}
	clk.Advance(2 * time.Minute)
	if _, _, err := orchSvc.DepositHandoffNote(ctx, sess1Actor, sessIDs[0], "Warm note for worker 1."); err != nil {
		t.Fatalf("DepositHandoffNote hibernate: %v", err)
	}
	var activityAfter time.Time
	if err := pool.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, threadIDs[0]).Scan(&activityAfter); err != nil {
		t.Fatalf("query thread activity after deposit: %v", err)
	}
	if !activityAfter.Equal(activityBefore) {
		t.Fatalf("last_activity_at changed on note_deposited: before=%v after=%v", activityBefore, activityAfter)
	}
	var stage1, hibFlag string
	if err := pool.QueryRow(ctx, `
		SELECT event_data->>'stage', COALESCE(event_data->>'hibernated', '')
		FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event = 'invited' AND event_data->>'by' = 'handoff'
		ORDER BY id DESC LIMIT 1
	`, threadIDs[0]).Scan(&stage1, &hibFlag); err != nil {
		t.Fatalf("query hibernate stage 1 line: %v", err)
	}
	if stage1 != domain.HandoffLineStageNoteDeposited || hibFlag != "true" {
		t.Fatalf("hibernate stage 1 = (%q, hibernated=%q), want (%q, true)", stage1, hibFlag, domain.HandoffLineStageNoteDeposited)
	}
	undelivered, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
		SessionID: observerSessID, AgentID: observerAgentID,
	}, 0, 0, 20)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems after note_deposited: %v", err)
	}
	if len(undelivered) != 0 {
		t.Fatalf("expected 0 undelivered items for passive handoff stage line, got %d", len(undelivered))
	}

	// Hibernate Stage 2: waking via PostMessage posts launch_requested.
	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: ownerID, UserLogin: "hib_batch"}
	if _, err := msgSvc.PostMessage(ctx, opActor, app.PostMessageInput{
		ThreadID: threadIDs[0], Content: "Please resume worker 1.",
	}); err != nil {
		t.Fatalf("PostMessage wake: %v", err)
	}
	var stage2Count int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event = 'invited'
		  AND event_data->>'by' = 'handoff' AND event_data->>'stage' = $2
	`, threadIDs[0], domain.HandoffLineStageLaunchRequested).Scan(&stage2Count); err != nil {
		t.Fatalf("count launch_requested stage lines: %v", err)
	}
	if stage2Count != 1 {
		t.Fatalf("launch_requested lines on wake = %d, want 1", stage2Count)
	}

	// Classic handoff: DepositHandoffNote emits both note_deposited (hibernated absent) and launch_requested.
	classicSessID, classicThreadID := seedAttachedSession(99)
	if _, err := orchSvc.RequestHandoff(ctx, opActor, classicSessID, app.RequestHandoffInput{
		Reason: "classic check",
	}); err != nil {
		t.Fatalf("RequestHandoff classic: %v", err)
	}
	classicActor := domain.Actor{
		Kind: domain.ActorSession, UserID: ownerID, MachineID: machineID,
		MachineName: "batch-host", AgentID: agentID, AgentName: "batch-worker", SessionID: classicSessID,
	}
	if _, _, err := orchSvc.DepositHandoffNote(ctx, classicActor, classicSessID, "Classic handoff note."); err != nil {
		t.Fatalf("DepositHandoffNote classic: %v", err)
	}
	rows, err := pool.Query(ctx, `
		SELECT event_data->>'stage', COALESCE(event_data->>'hibernated', '')
		FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event = 'invited' AND event_data->>'by' = 'handoff'
		ORDER BY id ASC
	`, classicThreadID)
	if err != nil {
		t.Fatalf("query classic stage lines: %v", err)
	}
	defer rows.Close()
	var stages []string
	for rows.Next() {
		var st, hib string
		if err := rows.Scan(&st, &hib); err != nil {
			t.Fatalf("scan classic stage: %v", err)
		}
		if hib == "true" {
			t.Fatalf("classic handoff stage %q must not set hibernated=true", st)
		}
		stages = append(stages, st)
	}
	if len(stages) != 2 || stages[0] != domain.HandoffLineStageNoteDeposited || stages[1] != domain.HandoffLineStageLaunchRequested {
		t.Fatalf("classic handoff stages = %v, want [%s %s]", stages, domain.HandoffLineStageNoteDeposited, domain.HandoffLineStageLaunchRequested)
	}
}

// TestWarmHibernateSkipsDeliveryUnavailableSessionsPG17 verifies that the
// warm-hibernation tick never triggers a hibernation handoff for a session
// delivery cannot reach right now (credit-paused, suspended provider, blocked
// delivery, missing deliverer, or held for a credit switch), and triggers it
// cleanly once the blocker clears.
func TestWarmHibernateSkipsDeliveryUnavailableSessionsPG17(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	tx := postgres.NewTxManager(pool)
	bus := &fakeEventBus{}
	eph := postgres.NewEphemeralStore(pool, clk)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool).WithClock(clk)
	workerRepo := postgres.NewWorkerRepo(pool)

	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetLogger(logger)

	workerCfg := app.DefaultWorkerConfig()
	workerCfg.Location = time.UTC
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, workerCfg)
	workerSvc.SetWarmHibernateOrchestrator(orchSvc)

	var ownerID, machineID, humanAgentID, agentID, toolAccountID, instID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin,
			warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min)
		VALUES ('hib_del', 'Delivery Skip Operator', 'hib_del@example.test', TRUE, TRUE, 45, 50000)
		RETURNING id
	`).Scan(&ownerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hib-del-host', 'machine', TRUE) RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', 'hib_del', '', $2) RETURNING id
	`, machineID, ownerID).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Sub', 'subscription', 'anthropic:hib-del') RETURNING id
	`, ownerID).Scan(&toolAccountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'claude-code', '1.0.0', $2, 'supported') RETURNING id
	`, machineID, toolAccountID).Scan(&instID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'hib-del-worker', 'example/repo') RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}

	// seedIdle seeds one idle fill-gauge session above the floor; deliverer
	// stays NULL when the scenario needs an unreachable session.
	seedIdle := func(code string, deliverer *string) int64 {
		var sessID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, cwd, installation_id, tool_account_id, deliverer)
			VALUES ($1, $2, $3, 'claude-code', 'push', $4, $5, '/work/example-repo', $6, $7, $8)
			RETURNING id
		`, agentID, code, "sk-"+code, baseNow.Add(-50*time.Minute), baseNow, instID, toolAccountID, deliverer).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at)
			VALUES ($1, 80000, 200000, 'fill', 'ok', $2)
		`, sessID, baseNow.Add(-5*time.Minute)); err != nil {
			t.Fatalf("seed session_metrics %s: %v", code, err)
		}
		var threadID int64
		resJSON, _ := json.Marshal(map[string]any{"session_id": "sk-" + code})
		paramsJSON, _ := json.Marshal(map[string]any{"machine_id": machineID, "tool": "claude-code"})
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (
				type, target_installation_id, target_tool_account_id,
				requester_kind, requester_handle, depth, state, parameters, result, requested_at, finished_at
			) VALUES ('odea/host.session.spawn', $1, $2, 'operator', 'hib_del@agora', 1, 'done', $3, $4, $5, $5)
		`, instID, toolAccountID, paramsJSON, resJSON, baseNow.Add(-50*time.Minute)); err != nil {
			t.Fatalf("seed spawn action for %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Delivery Skip ' || $1, $2, $3, $4, 'open', $4, 'personal', $5)
			RETURNING id
		`, code, agentID, sessID, baseNow.Add(-50*time.Minute), ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, threadID, agentID, sessID, baseNow.Add(-50*time.Minute), humanAgentID); err != nil {
			t.Fatalf("seed participants %s: %v", code, err)
		}
		return sessID
	}
	connector := "connector"
	wantTick := func(want int, phase string) {
		t.Helper()
		triggered, err := workerSvc.RunWarmHibernateTick(ctx)
		if err != nil {
			t.Fatalf("%s: RunWarmHibernateTick: %v", phase, err)
		}
		if triggered != want {
			t.Fatalf("%s: triggered = %d, want %d", phase, triggered, want)
		}
	}

	// (a) Credit-paused (fresh quota at 100% with a future reset): skipped, then
	// hibernated once the quota is no longer at the wall.
	seedIdle("dela1", &connector)
	if _, err := pool.Exec(ctx, `
		INSERT INTO quotas (tool_account_id, scope, window_name, utilization, resets_at, measured_at, source, reliability)
		VALUES ($1, '', '5h', 100.0, $2, $3, 'connector', 'official')
	`, toolAccountID, baseNow.Add(2*time.Hour), baseNow); err != nil {
		t.Fatalf("seed exhausted quota: %v", err)
	}
	wantTick(0, "credit paused")
	if _, err := pool.Exec(ctx, `UPDATE quotas SET utilization = 10.0`); err != nil {
		t.Fatalf("relax quota: %v", err)
	}
	wantTick(1, "credit resumed")

	// (b) Suspended provider (switches sessions): skipped, then hibernated
	// once the suspension is lifted.
	seedIdle("dela2", &connector)
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by, switches_sessions)
		VALUES ($1, 'suspended', 'confirmed', $2, 'operator', TRUE)
	`, toolAccountID, baseNow); err != nil {
		t.Fatalf("seed suspension: %v", err)
	}
	wantTick(0, "suspended")
	if _, err := pool.Exec(ctx, `DELETE FROM tool_account_choices`); err != nil {
		t.Fatalf("lift suspension: %v", err)
	}
	wantTick(1, "suspension lifted")

	// (c) delivery_blocked set: skipped, then hibernated once cleared.
	sessC := seedIdle("dela3", &connector)
	if _, err := pool.Exec(ctx, `
		UPDATE sessions SET delivery_blocked = 'guardrail refusal', delivery_blocked_at = $2 WHERE id = $1
	`, sessC, baseNow); err != nil {
		t.Fatalf("block delivery: %v", err)
	}
	wantTick(0, "delivery blocked")
	if _, err := pool.Exec(ctx, `UPDATE sessions SET delivery_blocked = NULL, delivery_blocked_at = NULL WHERE id = $1`, sessC); err != nil {
		t.Fatalf("unblock delivery: %v", err)
	}
	wantTick(1, "delivery unblocked")

	// (d) deliverer NULL: unreachable, then hibernated once the connector claims it.
	sessD := seedIdle("dela4", nil)
	wantTick(0, "no deliverer")
	if _, err := pool.Exec(ctx, `UPDATE sessions SET deliverer = 'connector' WHERE id = $1`, sessD); err != nil {
		t.Fatalf("claim deliverer: %v", err)
	}
	wantTick(1, "deliverer claimed")

	// (e) Held for an in-flight credit switch: skipped, then hibernated once
	// the switch handoff is gone.
	sessE := seedIdle("dela5", &connector)
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, parameters, handoff_note, reason, requested_at, due_at, trigger_kind)
		VALUES ($1, $2, 'launch', 'operator', 'hib_del@agora', $3, $4::jsonb, 'credit switch', 'credit', $5, $6, 'auto')
	`, sessE, agentID, ownerID, `{"credit_switch": true}`, baseNow.Add(-10*time.Minute), baseNow.Add(50*time.Minute)); err != nil {
		t.Fatalf("seed credit-switch handoff: %v", err)
	}
	wantTick(0, "credit switch held")
	if _, err := pool.Exec(ctx, `DELETE FROM handoffs WHERE session_id = $1 AND state = 'launch'`, sessE); err != nil {
		t.Fatalf("clear credit-switch handoff: %v", err)
	}
	wantTick(1, "credit switch done")
}
