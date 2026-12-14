package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestHandoffRequestAndDepositEnrichedPromptPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	txMgr := postgres.NewTxManager(pool)
	clk := &p2aFakeClock{now: now}
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)

	// Record a previous spawn action with worktree isolation on claude-code.
	prevParams, _ := json.Marshal(map[string]any{
		"tool":      "claude-code",
		"model":     "claude-opus-5-5",
		"reasoning": "high",
		"isolation": "worktree",
	})
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at
		) VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 2, 'done', $2, $3)
	`, sessAID, prevParams, now.Add(-10*time.Minute)); err != nil {
		t.Fatalf("seed previous spawn action: %v", err)
	}

	// Ensure claude-code installation exists on machine.
	inst, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: machineID,
		Tool:      "claude-code",
		Version:   "2.0.0",
	})
	if err != nil {
		t.Fatalf("upsert installation: %v", err)
	}

	// Seed an alive child session spawned by sessAID.
	childParams, _ := json.Marshal(map[string]any{"role": "sub-worker"})
	var childActionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_installation_id, requester_kind, requester_agent_id, requester_session_id,
			requester_handle, depth, state, parameters, requested_at
		) VALUES ('agora/host.session.spawn', $1, 'agent', $2, $3, 'agentA', 2, 'in_progress', $4, $5)
		RETURNING id
	`, inst.ID, agentAID, sessAID, childParams, now.Add(-5*time.Minute)).Scan(&childActionID); err != nil {
		t.Fatalf("seed child spawn action: %v", err)
	}

	// Seed an open thread with goal, participants, open request, active wakeup, pinned doc, active doc, and 4 messages.
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, goal, owner_user_id, scope, access, created_by, created_session, last_activity_at)
		VALUES ($1, $2, $3, 'personal', 'free', $4, $5, $6)
		RETURNING id
	`, "Parity Thread "+suffix, "Deliver full handoff parity", userID, agentAID, sessAID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0), ($1, $5, NULL, 'member', $4, 0)
	`, threadID, agentAID, sessAID, now, agentBID); err != nil {
		t.Fatalf("insert participants: %v", err)
	}

	var reqMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'request', $3, 'Please complete deliverable 3', $4)
		RETURNING id
	`, threadID, userID, agentBID, now.Add(-4*time.Minute)).Scan(&reqMsgID); err != nil {
		t.Fatalf("insert request message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO request_statuses (message_id, agent_id, session_id)
		VALUES ($1, $2, $3)
	`, reqMsgID, agentAID, sessAID); err != nil {
		t.Fatalf("insert request_status: %v", err)
	}

	for i := 1; i <= 4; i++ {
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, $4, $5)
		`, threadID, userID, agentBID, fmt.Sprintf("thread message %d", i), now.Add(time.Duration(-4+i)*time.Minute)); err != nil {
			t.Fatalf("insert message %d: %v", i, err)
		}
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO wakeups (thread_id, number, body, first_fire_at, interval_seconds, ends_at, next_fire_at, set_by_agent, set_by_session, state)
		VALUES ($1, 1, 'Check CI status', $2, 1800, $3, $4, $5, $6, 'active')
	`, threadID, now, now.Add(2*time.Hour), now.Add(30*time.Minute), agentAID, sessAID); err != nil {
		t.Fatalf("insert wakeup: %v", err)
	}

	var pinnedDeckID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, nature, audience, pinned_at)
		VALUES ($1, 'Design Spec', $2, $3, 'read', 'agents', $4)
		RETURNING id
	`, threadID, agentAID, sessAID, now).Scan(&pinnedDeckID); err != nil {
		t.Fatalf("insert pinned deck: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO documents (thread_id, deck_id, title, content, created_by, created_session, created_at)
		VALUES ($1, $2, 'Design Spec', 'pinned spec body', $3, $4, $5)
	`, threadID, pinnedDeckID, agentAID, sessAID, now); err != nil {
		t.Fatalf("insert pinned document: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO documents (thread_id, title, content, created_by, created_session, created_at)
		VALUES ($1, 'Working Notes', 'active doc body', $2, $3, $4)
	`, threadID, agentAID, sessAID, now); err != nil {
		t.Fatalf("insert active document: %v", err)
	}

	// Ensure claude-code installation exists on machine.
	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: machineID,
		Tool:      "claude-code",
		Version:   "2.0.0",
	}); err != nil {
		t.Fatalf("upsert installation: %v", err)
	}

	// 1. Outgoing RequestHandoff emits rich line_request + memory_aid_lines.
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner", PlatformAdmin: true}
	h, err := orchSvc.RequestHandoff(ctx, actor, sessAID, RequestHandoffInput{
		DelayMinutes: 5,
	})
	if err != nil {
		t.Fatalf("RequestHandoff: %v", err)
	}
	if h.State != domain.HandoffStateNote {
		t.Fatalf("handoff state = %q, want handoff_note", h.State)
	}

	rows, err := pool.Query(ctx, `SELECT line FROM breadcrumbs WHERE to_session = $1 ORDER BY id ASC`, sessAID)
	if err != nil {
		t.Fatalf("query breadcrumbs: %v", err)
	}
	var bcs []string
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		bcs = append(bcs, line)
	}
	rows.Close()
	if len(bcs) < 2 {
		t.Fatalf("expected at least 2 breadcrumbs (request + memory aid), got %d: %v", len(bcs), bcs)
	}
	if !strings.Contains(bcs[0], "agora help handoff-note") {
		t.Fatalf("first breadcrumb missing agora help handoff-note: %q", bcs[0])
	}
	if !strings.Contains(bcs[1], fmt.Sprintf("#%d", threadID)) || !strings.Contains(bcs[1], "1 pinned") || !strings.Contains(bcs[1], "1 wake.") {
		t.Fatalf("memory aid breadcrumb missing thread details: %q", bcs[1])
	}

	// 2. DepositHandoffNote without continuity headings succeeds (non-blocking) and builds enriched instruction.
	noteWithoutHeadings := "## In progress\nFinishing parity tests."
	sessActor := domain.Actor{Kind: domain.ActorSession, UserID: userID, AgentID: agentAID, SessionID: sessAID, AgentName: "a", MachineName: "m"}
	updatedH, launchAct, err := orchSvc.DepositHandoffNote(ctx, sessActor, sessAID, noteWithoutHeadings)
	if err != nil {
		t.Fatalf("DepositHandoffNote should not block on missing headings: %v", err)
	}
	if updatedH.State != domain.HandoffStateLaunch {
		t.Fatalf("updated handoff state = %q, want launch", updatedH.State)
	}
	if launchAct.Depth != 2 {
		t.Fatalf("inherited depth = %d, want 2", launchAct.Depth)
	}

	var actParams map[string]any
	if err := json.Unmarshal(launchAct.Parameters, &actParams); err != nil {
		t.Fatalf("unmarshal launch action params: %v", err)
	}
	if iso, _ := actParams["isolation"].(string); iso != "worktree" {
		t.Fatalf("inherited isolation = %q, want worktree", iso)
	}
	instr, _ := actParams["instruction"].(string)
	for _, want := range []string{
		"Handoff brief from ",
		fmt.Sprintf(`#%d "sub-worker"`, childActionID),
		"## 📌 Pinned documents to read before acting",
		"Design Spec",
		"## ⏰ Scheduled wake-ups (advisory)",
		"Check CI status",
		"## System inventory of your taken-over threads (most recent first)",
		"Goal: Deliver full handoff parity",
		"Requests for you:",
		"Working Notes",
		"Handoff note:",
		"Finishing parity tests.",
		"thread message 4",
		"thread message 3",
		"thread message 2",
	} {
		if !strings.Contains(instr, want) {
			t.Errorf("successor instruction missing %q\n--- instruction ---\n%s", want, instr)
		}
	}
	// Normal handoff only includes the domain.HandoffLastN latest messages
	// per thread. The seeded request message is older than all four thread
	// messages, so thread message i is included iff HandoffLastN >= 5-i.
	for i := 1; i <= 4; i++ {
		content := fmt.Sprintf("thread message %d", i)
		if domain.HandoffLastN >= 5-i {
			if !strings.Contains(instr, content) {
				t.Errorf("normal handoff should include %q (within %d latest messages)", content, domain.HandoffLastN)
			}
		} else if strings.Contains(instr, content) {
			t.Errorf("normal handoff should only include %d latest messages, but included %q", domain.HandoffLastN, content)
		}
	}
}

func TestHandoffInventoryMarksThreadsReadOutsidePostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)
	userID, _, humanID, agentID, sessID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	otherID, _, otherHumanID, otherAgentID, _, _, _ := seedO4UserAndAgents(t, ctx, pool, randomAuditSuffix(t))

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	want := map[int64]bool{}
	open := func(subject string, outside bool, others ...int64) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, owner_user_id, scope, created_by, created_session)
			VALUES ($1, $2, 'personal', $3, $4) RETURNING id
		`, subject, userID, agentID, sessID).Scan(&id); err != nil {
			t.Fatalf("insert thread: %v", err)
		}
		exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, id, agentID, sessID)
		for _, a := range others {
			exec(`INSERT INTO thread_participants (thread_id, agent_id, role) VALUES ($1, $2, 'member')`, id, a)
		}
		want[id] = outside
		return id
	}
	gateway := func(threadID int64, expires time.Time, revoked *time.Time) {
		t.Helper()
		exec(`
			INSERT INTO gateways (thread_id, name, agent_id, salt, code_hash, created_by, expires_at, revoked_at)
			VALUES ($1, 'Guest', $2, 'salt', $3, 'owner', $4, $5)
		`, threadID, agentID, fmt.Sprintf("code-%d-%s", threadID, suffix), expires, revoked)
	}

	open("only the owner", false, humanID)
	open("another human", true, otherHumanID)
	open("another human's agent", true, otherAgentID)
	gateway(open("a guest", true), now.Add(time.Hour), nil)
	gateway(open("an expired guest", true), now.Add(-time.Hour), nil)
	gateway(open("a revoked guest", false), now.Add(time.Hour), &now)
	foreign := open("someone else's thread", true)
	exec(`UPDATE threads SET owner_user_id = $2 WHERE id = $1`, foreign, otherID)

	inv, err := postgres.NewOrchestrationRepo(pool).BuildSessionThreadInventory(ctx, sessID, agentID, now)
	if err != nil {
		t.Fatalf("BuildSessionThreadInventory: %v", err)
	}
	if len(inv) != len(want) {
		t.Fatalf("inventory has %d threads, want %d", len(inv), len(want))
	}
	for _, th := range inv {
		if th.Outside != want[th.ID] {
			t.Errorf("thread %q: outside = %v, want %v", th.Subject, th.Outside, want[th.ID])
		}
	}
}

func TestHandoffLevelArbitrationAndCrossToolPurgePostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, _, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	txMgr := postgres.NewTxManager(pool)
	clk := &p2aFakeClock{now: now}
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)

	// Mark session as running claude-opus-5-5 with max effort and worktree isolation.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET model = 'claude-opus-5-5', reasoning = 'max' WHERE id = $1`, sessAID); err != nil {
		t.Fatalf("update session model/reasoning: %v", err)
	}
	prevParams, _ := json.Marshal(map[string]any{"tool": "claude-code", "isolation": "worktree"})
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
		VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 1, 'done', $2, $3)
	`, sessAID, prevParams, now.Add(-5*time.Minute)); err != nil {
		t.Fatalf("seed prev spawn: %v", err)
	}

	// Register anthropic (saturated 95%) and google (low 10%) accounts + installations.
	accAnth, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{OwnerUserID: userID, Provider: "anthropic", Label: "Anth", Type: "subscription", Key: "anth-" + suffix, CreatedAt: now})
	if err != nil {
		t.Fatalf("upsert anthropic account: %v", err)
	}
	accGoog, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{OwnerUserID: userID, Provider: "google", Label: "Goog", Type: "subscription", Key: "goog-" + suffix, CreatedAt: now})
	if err != nil {
		t.Fatalf("upsert google account: %v", err)
	}
	u95, u10 := 95.0, 10.0
	_, _ = orchRepo.UpsertQuota(ctx, userID, domain.QuotaWindow{ToolAccountID: accAnth.ID, Scope: "", WindowName: "5h", Utilization: &u95, MeasuredAt: now})
	_, _ = orchRepo.UpsertQuota(ctx, userID, domain.QuotaWindow{ToolAccountID: accGoog.ID, Scope: "", WindowName: "5h", Utilization: &u10, MeasuredAt: now})

	_, _ = orchRepo.UpsertInstallation(ctx, domain.Installation{MachineID: machineID, Tool: "claude-code", Version: "2.0.0", ToolAccountID: &accAnth.ID})
	_, _ = orchRepo.UpsertInstallation(ctx, domain.Installation{MachineID: machineID, Tool: "gemini", Version: "1.0.0", ToolAccountID: &accGoog.ID})

	actor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner", PlatformAdmin: true}

	// Invalid --level must return 422.
	if _, err := orchSvc.RequestHandoff(ctx, actor, sessAID, RequestHandoffInput{Level: "nonexistent"}); err == nil {
		t.Fatal("expected 422 error for invalid --level")
	}

	// RequestHandoff with --level basic must arbitrate to google/gemini (lower pressure)
	// and purge claude-code's incompatible worktree isolation and "max" reasoning!
	h, err := orchSvc.RequestHandoff(ctx, actor, sessAID, RequestHandoffInput{
		Level:       "basic",
		HandoffNote: "Emergency credit rescue fallback.",
		Reason:      "credit exhausted",
		TriggerKind: "auto",
	})
	if err != nil {
		t.Fatalf("RequestHandoff with --level basic: %v", err)
	}
	var hParams map[string]any
	if err := json.Unmarshal(h.Parameters, &hParams); err != nil {
		t.Fatalf("unmarshal handoff params: %v", err)
	}
	if tool, _ := hParams["tool"].(string); tool != "gemini" {
		t.Fatalf("arbitrated tool = %q, want gemini", tool)
	}
	if model, _ := hParams["model"].(string); model != "gemini-4-hydrogen-low" {
		t.Fatalf("arbitrated model for basic = %q, want gemini-4-hydrogen-low", model)
	}
	if iso, _ := hParams["isolation"].(string); iso != "" {
		t.Fatalf("cross-tool isolation should be purged, got %q", iso)
	}
	if rsn, _ := hParams["reasoning"].(string); rsn != "" {
		t.Fatalf("cross-tool incompatible reasoning 'max' should be purged, got %q", rsn)
	}

	// Verify emergency rescue prompt was placed on the launch action.
	if h.ActionID == nil {
		t.Fatal("expected immediate launch action_id")
	}
	act, err := orchRepo.GetActionByID(ctx, *h.ActionID)
	if err != nil {
		t.Fatalf("GetActionByID: %v", err)
	}
	var actParams map[string]any
	_ = json.Unmarshal(act.Parameters, &actParams)
	instr, _ := actParams["instruction"].(string)
	if !strings.Contains(instr, "⚠️ EMERGENCY RELAUNCH — there was a cut-off (subscription credit exhausted)") {
		t.Fatalf("expected emergency header in instruction, got:\n%s", instr)
	}
}

func TestHandoffFullTransferAttachmentGuardFinishAndReturnCooldownPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, agentBID, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	txMgr := postgres.NewTxManager(pool)
	clk := &p2aFakeClock{now: now}
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)

	// Attach an in-memory ephemeral store so we can test mid-turn gentle end + FinishHandoffIfIdle.
	eph := &handoffTestEphemeral{presences: map[int64]ports.SessionPresence{}}
	orchSvc.SetEphemeralStore(eph)

	// Mark sessAID as spawned by Agora so _finish_old terminates it (or defers when in-turn).
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, result, requested_at)
		VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 1, 'done', '{}'::jsonb, '{"job":"job-old"}'::jsonb, $2)
	`, sessAID, now.Add(-15*time.Minute)); err != nil {
		t.Fatalf("seed old spawn action: %v", err)
	}

	// Create team + availability + announcement + take for sessAID.
	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (name) VALUES ($1) RETURNING id`, "org-"+suffix).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (organization_id, name, is_default) VALUES ($1, $2, true) RETURNING id`, orgID, "team-"+suffix).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	var availID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4)
		RETURNING id
	`, agentAID, teamID, userID, sessAID).Scan(&availID); err != nil {
		t.Fatalf("insert availability: %v", err)
	}

	// Open thread owned & mandated by sessAID with a directed message, a request_status, an unread breadcrumb, and an announcement_take.
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, mandate_mode, mandate_holder, mandate_session, last_activity_at)
		VALUES ($1, $2, 'personal', 'free', $3, $4, 'fixed', $3, $4, $5)
		RETURNING id
	`, "Transfer Thread "+suffix, userID, agentAID, sessAID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0)
	`, threadID, agentAID, sessAID, now)

	var reqMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, for_agent, for_session, content, created_at)
		VALUES ($1, $2, 'request', $3, $4, $5, 'Transfer me', $6)
		RETURNING id
	`, threadID, userID, agentBID, agentAID, sessAID, now).Scan(&reqMsgID); err != nil {
		t.Fatalf("insert directed request: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO request_statuses (message_id, agent_id, session_id) VALUES ($1, $2, $3)`, reqMsgID, agentAID, sessAID); err != nil {
		t.Fatalf("insert request_status: %v", err)
	}
	var unreadBCID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, kind, line, created_at)
		VALUES ($1, $2, 'signal', 'unread signal', $3)
		RETURNING id
	`, agentAID, sessAID, now).Scan(&unreadBCID); err != nil {
		t.Fatalf("insert breadcrumb: %v", err)
	}

	// Announcement + take for sessAID.
	var annMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'announcement', $4)
		RETURNING id
	`, threadID, userID, agentBID, now).Scan(&annMsgID); err != nil {
		t.Fatalf("insert announcement msg: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO announcements (message_id, team_id)
		VALUES ($1, $2)
	`, annMsgID, teamID); err != nil {
		t.Fatalf("insert announcement: %v", err)
	}
	var takeID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO announcement_takes (message_id, agent_id, session_id)
		VALUES ($1, $2, $3)
		RETURNING id
	`, annMsgID, agentAID, sessAID).Scan(&takeID); err != nil {
		t.Fatalf("insert announcement_take: %v", err)
	}

	// 1. Test check_rattachement guard: mismatched agent without tool change abandons handoff!
	due := now.Add(10 * time.Minute)
	hBad, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessAID,
		AgentID:         agentAID,
		State:           domain.HandoffStateLaunch,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		HandoffNote:     "note",
		Parameters:      []byte(`{"tool":"claude-code","tool_changed":false}`),
		RequestedAt:     now,
		DueAt:           &due,
		TriggerKind:     "manual",
	})
	if err != nil {
		t.Fatalf("CreateHandoff hBad: %v", err)
	}
	badSessDetail, err := sessRepo.GetSessionByID(ctx, sessBID)
	if err != nil {
		t.Fatalf("GetSessionByID sessBID: %v", err)
	}
	err = txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		done, _, _, txErr := orchSvc.completeHandoffInAttachTx(txCtx, domain.Action{ID: 999999}, badSessDetail, hBad.ID, now)
		if done {
			t.Fatal("mismatched agent attachment must not complete handoff")
		}
		return txErr
	})
	if err != nil {
		t.Fatalf("completeHandoffInAttachTx guard: %v", err)
	}
	hBadAfter, _ := orchRepo.GetHandoffByID(ctx, hBad.ID)
	if hBadAfter.State != domain.HandoffStateAbandoned {
		t.Fatalf("hBad state = %q, want abandoned", hBadAfter.State)
	}

	// 2. Test full transfer + mid-turn gentle end + FinishHandoffIfIdle + retour/muette + 30m AFTER_RETURN guard.
	succSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "s" + suffix[:4],
		SessionKey: "sk-succ-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now,
	})
	if err != nil {
		t.Fatalf("CreateSession successor: %v", err)
	}
	hGood, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessAID,
		AgentID:         agentAID,
		State:           domain.HandoffStateLaunch,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		HandoffNote:     "note",
		RequestedAt:     now,
		DueAt:           &due,
		TriggerKind:     "manual",
	})
	if err != nil {
		t.Fatalf("CreateHandoff hGood: %v", err)
	}
	succDetail, _ := sessRepo.GetSessionByID(ctx, succSess.ID)

	// Mark predecessor as mid-turn to verify gentle end deferral.
	inTurnTrue := true
	eph.presences[sessAID] = ports.SessionPresence{SessionID: sessAID, InTurn: &inTurnTrue}

	err = txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		done, _, _, txErr := orchSvc.completeHandoffInAttachTx(txCtx, domain.Action{ID: 888888}, succDetail, hGood.ID, now)
		if txErr != nil || !done {
			t.Fatalf("completeHandoffInAttachTx hGood: done=%v err=%v", done, txErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("tx hGood: %v", err)
	}
	orchSvc.afterHandoffAttached(ctx, hGood.ID, succDetail, now)

	// Verify all 7 entity transfers!
	var gotReqSess, gotBCSess, gotCreatedSess, gotMandateSess, gotForSess, gotLiaisonSess, gotTakeSess int64
	_ = pool.QueryRow(ctx, `SELECT session_id FROM request_statuses WHERE message_id = $1`, reqMsgID).Scan(&gotReqSess)
	_ = pool.QueryRow(ctx, `SELECT to_session FROM breadcrumbs WHERE id = $1`, unreadBCID).Scan(&gotBCSess)
	_ = pool.QueryRow(ctx, `SELECT created_session, mandate_session FROM threads WHERE id = $1`, threadID).Scan(&gotCreatedSess, &gotMandateSess)
	_ = pool.QueryRow(ctx, `SELECT for_session FROM messages WHERE id = $1`, reqMsgID).Scan(&gotForSess)
	_ = pool.QueryRow(ctx, `SELECT liaison_session_id FROM availabilities WHERE id = $1`, availID).Scan(&gotLiaisonSess)
	_ = pool.QueryRow(ctx, `SELECT session_id FROM announcement_takes WHERE id = $1`, takeID).Scan(&gotTakeSess)

	for name, got := range map[string]int64{
		"request_statuses":   gotReqSess,
		"breadcrumbs":        gotBCSess,
		"created_session":    gotCreatedSess,
		"mandate_session":    gotMandateSess,
		"messages.for_sess":  gotForSess,
		"availabilities":     gotLiaisonSess,
		"announcement_takes": gotTakeSess,
	} {
		if got != succSess.ID {
			t.Errorf("%s transferred session_id = %d, want %d", name, got, succSess.ID)
		}
	}

	// Predecessor was mid-turn, so end_mode must still be empty and wait_ends_at set.
	hPending, _ := orchRepo.GetHandoffByID(ctx, hGood.ID)
	if hPending.EndMode != "" || hPending.WaitEndsAt == nil {
		t.Fatalf("expected deferred gentle end, got end_mode=%q wait_ends_at=%v", hPending.EndMode, hPending.WaitEndsAt)
	}

	// FinishHandoffIfIdle while still in-turn within 5m returns false.
	finished, err := orchSvc.FinishHandoffIfIdle(ctx, sessAID)
	if err != nil || finished {
		t.Fatalf("FinishHandoffIfIdle while in-turn = (%v, %v), want (false, nil)", finished, err)
	}

	// Once idle, FinishHandoffIfIdle queues terminate action and sets end_mode = terminated.
	inTurnFalse := false
	eph.presences[sessAID] = ports.SessionPresence{SessionID: sessAID, InTurn: &inTurnFalse}
	finished, err = orchSvc.FinishHandoffIfIdle(ctx, sessAID)
	if err != nil || !finished {
		t.Fatalf("FinishHandoffIfIdle once idle = (%v, %v), want (true, nil)", finished, err)
	}
	hEnded, _ := orchRepo.GetHandoffByID(ctx, hGood.ID)
	if hEnded.EndMode != domain.HandoffEndTerminated || hEnded.EndActionID == nil {
		t.Fatalf("expected end_mode=terminated with end_action_id, got (%q, %v)", hEnded.EndMode, hEnded.EndActionID)
	}

	// Verify silent ("muette") tracking before successor posts.
	clk.now = now.Add(12 * time.Minute)
	retSt, err := orchSvc.GetHandoffReturnStatus(ctx, hGood.ID, 10)
	if err != nil || retSt == nil || retSt.State != domain.HandoffReturnSilent {
		t.Fatalf("expected silent return status at +12m, got %+v err=%v", retSt, err)
	}
	silentList, err := orchSvc.ListSilentHandoffs(ctx, userID, 10)
	if err != nil || len(silentList) != 1 || silentList[0].ID != hGood.ID {
		t.Fatalf("expected 1 silent handoff (%d), got %+v err=%v", hGood.ID, silentList, err)
	}

	// Successor posts its return message -> status becomes "returned" and 30m AFTER_RETURN guard blocks auto-handoff!
	retTime := now.Add(13 * time.Minute)
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'Successor ready: taking over.', $5)
	`, threadID, userID, agentAID, succSess.ID, retTime); err != nil {
		t.Fatalf("insert successor return message: %v", err)
	}
	clk.now = retTime.Add(10 * time.Minute)
	retSt, err = orchSvc.GetHandoffReturnStatus(ctx, hGood.ID, 10)
	if err != nil || retSt == nil || retSt.State != domain.HandoffReturnReturned {
		t.Fatalf("expected returned status after message, got %+v err=%v", retSt, err)
	}
	// Auto-handoff at +10m after return must be blocked by 30m AFTER_RETURN guard!
	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner", PlatformAdmin: true}
	if _, err := orchSvc.RequestHandoff(ctx, opActor, succSess.ID, RequestHandoffInput{TriggerKind: "auto"}); err == nil {
		t.Fatal("expected auto-handoff to be blocked during 30m AFTER_RETURN cooldown")
	}
	// At +31m after return, cooldown has expired and auto-handoff is allowed!
	clk.now = retTime.Add(31 * time.Minute)
	if active, _ := orchSvc.IsHandoffReturnCooldownActive(ctx, succSess.ID); active {
		t.Fatal("expected AFTER_RETURN cooldown to expire after 30m")
	}
	_ = machineID
}

type handoffTestEphemeral struct {
	ports.EphemeralStore
	presences map[int64]ports.SessionPresence
}

func (e *handoffTestEphemeral) SetPresence(_ context.Context, p ports.SessionPresence, _ time.Duration) error {
	e.presences[p.SessionID] = p
	return nil
}

func (e *handoffTestEphemeral) GetPresence(_ context.Context, sessionID int64) (*ports.SessionPresence, error) {
	p, ok := e.presences[sessionID]
	if !ok {
		return nil, nil
	}
	cp := p
	return &cp, nil
}

func (e *handoffTestEphemeral) GetPresences(_ context.Context, sessionIDs []int64) (map[int64]ports.SessionPresence, error) {
	out := make(map[int64]ports.SessionPresence, len(sessionIDs))
	for _, id := range sessionIDs {
		if p, ok := e.presences[id]; ok {
			out[id] = p
		}
	}
	return out, nil
}

func (e *handoffTestEphemeral) DeletePresence(_ context.Context, sessionID int64) error {
	delete(e.presences, sessionID)
	return nil
}

func (e *handoffTestEphemeral) SetKV(_ context.Context, _ string, _ []byte, _ time.Duration) error {
	return nil
}

func (e *handoffTestEphemeral) GetKV(_ context.Context, _ string) ([]byte, bool, error) {
	return nil, false, nil
}

func (e *handoffTestEphemeral) DeleteKV(_ context.Context, _ string) error {
	return nil
}

func TestHandoffLevelEffortAndStatedFallbackPostgres(t *testing.T) {
	for _, tc := range []struct {
		name, models, wantModel, wantEffort, wantObtained string
	}{
		{"the effort of the chosen model wins over the old session's",
			`{"models":["claude-sonnet-5-5","claude-opus-5-5"]}`, "claude-opus-5-5", "high", ""},
		{"no expert on the machine: the fallback is stated",
			`{"models":["claude-sonnet-5-5"]}`, "claude-sonnet-5-5", "", "advanced"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := startAuditTestPostgres(t)
			ctx := context.Background()
			suffix := randomAuditSuffix(t)
			now := time.Now().UTC().Truncate(time.Second)
			userID, machineID, _, _, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
			orchRepo := postgres.NewOrchestrationRepo(pool)
			svc := NewOrchestrationService(postgres.NewTxManager(pool), orchRepo, postgres.NewMachineRepo(pool),
				postgres.NewSessionRepo(pool), nil, nil, &p2aFakeClock{now: now})
			if _, err := pool.Exec(ctx, `UPDATE sessions SET model = 'claude-opus-5-5', reasoning = 'medium' WHERE id = $1`, sessAID); err != nil {
				t.Fatal(err)
			}
			acc, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{OwnerUserID: userID, Provider: "anthropic", Label: "A", Type: "subscription", Key: "a-" + suffix, CreatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{MachineID: machineID, Tool: "claude-code", Version: "2.0.0", ToolAccountID: &acc.ID, Capabilities: []byte(tc.models)}); err != nil {
				t.Fatal(err)
			}
			actor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner", PlatformAdmin: true}
			h, err := svc.RequestHandoff(ctx, actor, sessAID, RequestHandoffInput{Level: "expert"})
			if err != nil {
				t.Fatal(err)
			}
			check := func(raw []byte) {
				t.Helper()
				var params map[string]any
				if err := json.Unmarshal(raw, &params); err != nil {
					t.Fatal(err)
				}
				if params["model"] != tc.wantModel {
					t.Fatalf("model = %v, want %s (%v)", params["model"], tc.wantModel, params)
				}
				if params["level"] != "expert" {
					t.Fatalf("level = %v, want expert", params["level"])
				}
				if tc.wantEffort != "" && params["reasoning"] != tc.wantEffort {
					t.Fatalf("effort = %v, want %s", params["reasoning"], tc.wantEffort)
				}
				f := levelFallbackOf(params)
				if tc.wantObtained == "" {
					if f != nil {
						t.Fatalf("unexpected fallback %+v", f)
					}
				} else if f == nil || f.Requested != "expert" || f.Obtained != tc.wantObtained ||
					!strings.Contains(f.Reason, "claude-opus-5-5-high (not offered on this machine)") {
					t.Fatalf("fallback = %+v", f)
				}
			}
			check(h.Parameters)
			// The delayed launch replays the same choice and the same statement.
			_, act, err := svc.DepositHandoffNote(ctx, actor, sessAID, "Goal: test")
			if err != nil {
				t.Fatal(err)
			}
			check(act.Parameters)
		})
	}
}

func TestInterAgentHandoffTransfersThreadRightsPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, _, humanAgentID, agentAID, sessAID, agentBID, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	txMgr := postgres.NewTxManager(pool)
	clk := &p2aFakeClock{now: now}
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)

	staleSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "st" + suffix[:3],
		SessionKey: "sk-stale-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now.Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateSession stale: %v", err)
	}
	siblingSess, err := sessRepo.CreateSession(ctx, domain.Session{
		AgentID:    agentAID,
		Code:       "sb" + suffix[:3],
		SessionKey: "sk-sibling-" + suffix,
		Adapter:    "claude",
		WakeMode:   "push",
		StartedAt:  now.Add(-30 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateSession sibling: %v", err)
	}

	insertThread := func(subject string, createdBy int64, createdSess *int64, mandateMode string, mandateHolder, mandateSess *int64) int64 {
		t.Helper()
		var tid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, mandate_mode, mandate_holder, mandate_session, last_activity_at)
			VALUES ($1, $2, 'personal', 'free', $3, $4, $5, $6, $7, $8)
			RETURNING id
		`, subject+"-"+suffix, userID, createdBy, createdSess, mandateMode, mandateHolder, mandateSess, now).Scan(&tid); err != nil {
			t.Fatalf("insert thread %s: %v", subject, err)
		}
		return tid
	}
	addPart := func(tid, aid int64, sid *int64, role string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, $4, $5, 0)
		`, tid, aid, sid, role, now); err != nil {
			t.Fatalf("insert participant thread=%d agent=%d: %v", tid, aid, err)
		}
	}

	// 1. Agent-level creator & mandate (NULL session pointers), predecessor leaves completely.
	tNullSess := insertThread("null-sess", agentAID, nil, "fixed", &agentAID, nil)
	addPart(tNullSess, agentAID, &sessAID, "member")

	// 2. Stale session pointers on predecessor agent, predecessor leaves completely.
	tStaleSess := insertThread("stale-sess", agentAID, &staleSess.ID, "floating", &agentAID, &staleSess.ID)
	addPart(tStaleSess, agentAID, &sessAID, "member")

	// 3. Another session of predecessor agent still participates and owns creator & mandate.
	tSiblingStillIn := insertThread("sibling-still-in", agentAID, &siblingSess.ID, "fixed", &agentAID, &siblingSess.ID)
	addPart(tSiblingStillIn, agentAID, &siblingSess.ID, "creator")
	addPart(tSiblingStillIn, agentAID, &sessAID, "member")

	// 4. Third-party owner & mandate holder.
	tOtherOwner := insertThread("other-owner", humanAgentID, nil, "floating", &humanAgentID, nil)
	addPart(tOtherOwner, humanAgentID, nil, "creator")
	addPart(tOtherOwner, agentAID, &sessAID, "member")

	due := now.Add(10 * time.Minute)
	h, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessAID,
		AgentID:         agentAID,
		State:           domain.HandoffStateLaunch,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		HandoffNote:     "cross-agent note",
		Parameters:      []byte(`{"tool":"gemini","tool_changed":true}`),
		RequestedAt:     now,
		DueAt:           &due,
		TriggerKind:     "manual",
	})
	if err != nil {
		t.Fatalf("CreateHandoff: %v", err)
	}
	succDetail, err := sessRepo.GetSessionByID(ctx, sessBID)
	if err != nil {
		t.Fatalf("GetSessionByID sessBID: %v", err)
	}

	if err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		done, _, _, txErr := orchSvc.completeHandoffInAttachTx(txCtx, domain.Action{ID: 777777}, succDetail, h.ID, now)
		if txErr != nil || !done {
			t.Fatalf("completeHandoffInAttachTx: done=%v err=%v", done, txErr)
		}
		return nil
	}); err != nil {
		t.Fatalf("WithinTx: %v", err)
	}

	assertThread := func(name string, tid, wantCreatedBy int64, wantCreatedSess *int64, wantMandateHolder, wantMandateSess *int64, wantSuccRole string) {
		t.Helper()
		var (
			gotCreatedBy     int64
			gotCreatedSess   *int64
			gotMandateHolder *int64
			gotMandateSess   *int64
			gotSuccRole      string
		)
		if err := pool.QueryRow(ctx, `
			SELECT created_by, created_session, mandate_holder, mandate_session
			FROM threads WHERE id = $1
		`, tid).Scan(&gotCreatedBy, &gotCreatedSess, &gotMandateHolder, &gotMandateSess); err != nil {
			t.Fatalf("%s: select thread: %v", name, err)
		}
		if err := pool.QueryRow(ctx, `
			SELECT role FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2 AND session_id = $3
		`, tid, agentBID, sessBID).Scan(&gotSuccRole); err != nil {
			t.Fatalf("%s: select successor participant: %v", name, err)
		}
		eqPtr := func(a, b *int64) bool {
			if a == nil && b == nil {
				return true
			}
			if a == nil || b == nil {
				return false
			}
			return *a == *b
		}
		if gotCreatedBy != wantCreatedBy || !eqPtr(gotCreatedSess, wantCreatedSess) {
			t.Errorf("%s: creator = (%d, %v), want (%d, %v)", name, gotCreatedBy, gotCreatedSess, wantCreatedBy, wantCreatedSess)
		}
		if !eqPtr(gotMandateHolder, wantMandateHolder) || !eqPtr(gotMandateSess, wantMandateSess) {
			t.Errorf("%s: mandate = (%v, %v), want (%v, %v)", name, gotMandateHolder, gotMandateSess, wantMandateHolder, wantMandateSess)
		}
		if gotSuccRole != wantSuccRole {
			t.Errorf("%s: successor participant role = %q, want %q", name, gotSuccRole, wantSuccRole)
		}
	}

	assertThread("null-sess", tNullSess, agentBID, &sessBID, &agentBID, &sessBID, "creator")
	assertThread("stale-sess", tStaleSess, agentBID, &sessBID, &agentBID, &sessBID, "creator")
	assertThread("sibling-still-in", tSiblingStillIn, agentAID, &siblingSess.ID, &agentAID, &siblingSess.ID, "member")
	assertThread("other-owner", tOtherOwner, humanAgentID, nil, &humanAgentID, nil, "member")
}
