package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestOrchestrationIntegrationEndToEnd(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, bus, clk)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login: "orch_owner", DisplayName: "Owner", Email: "owner@example.test", PlatformAdmin: true, State: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "worker-1", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	agent, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "gemini", "orch-agent", "agora", now)
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	sess, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agent.ID, Code: "orc01", Adapter: "gemini", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	machineActor := domain.Actor{
		Kind: domain.ActorMachine, UserID: user.ID, MachineID: mach.ID, MachineName: mach.Name,
	}
	agentActor := domain.Actor{
		Kind: domain.ActorSession, UserID: user.ID, MachineID: mach.ID, MachineName: mach.Name,
		SessionID: sess.ID, SessionCode: sess.Code, AgentID: agent.ID, AgentName: agent.Name,
	}
	humanActor := domain.Actor{
		Kind: domain.ActorOperator, UserID: user.ID, UserLogin: user.Login, PlatformAdmin: true,
	}

	// 1. Upsert installations with SemVer compatibility columns.
	insts, err := orchSvc.UpsertConnectorInstallations(ctx, machineActor, []app.InstallationItemInput{
		{
			Tool:             "gemini",
			Version:          "1.4.2",
			Provider:         "google",
			TestedMinVersion: "1.0.0",
			TestedMaxVersion: "2.0.0",
		},
		{
			Tool:             "claude-code",
			Version:          "2.5.0",
			Provider:         "anthropic",
			TestedMinVersion: "1.0.0",
			TestedMaxVersion: "2.0.0",
		},
		{
			Tool:             "zcode",
			Version:          "0.8.0",
			Provider:         "zai",
			TestedMinVersion: "1.0.0",
			TestedMaxVersion: "2.0.0",
		},
	})
	if err != nil {
		t.Fatalf("UpsertConnectorInstallations: %v", err)
	}
	if len(insts) != 3 {
		t.Fatalf("got %d installations, want 3", len(insts))
	}
	if insts[0].CompatStatus != domain.CompatStatusSupported {
		t.Fatalf("gemini compat = %s, want %s", insts[0].CompatStatus, domain.CompatStatusSupported)
	}
	if insts[1].CompatStatus != domain.CompatStatusUntestedNewer {
		t.Fatalf("claude-code compat = %s, want %s", insts[1].CompatStatus, domain.CompatStatusUntestedNewer)
	}
	if insts[2].CompatStatus != domain.CompatStatusUnsupportedOlder {
		t.Fatalf("zcode compat = %s, want %s", insts[2].CompatStatus, domain.CompatStatusUnsupportedOlder)
	}

	// 2. Upsert per-scope quotas (google gemini vs claude-gpt) and verify quota_history append.
	u20, u95, u40 := 20.0, 95.0, 40.0
	resets := now.Add(4 * time.Hour)
	quotas, err := orchSvc.UpsertConnectorQuotas(ctx, machineActor, []app.QuotaItemInput{
		{Provider: "google", Scope: "gemini", WindowName: "5h", Utilization: &u20, ResetsAt: &resets, Reliability: "official"},
		{Provider: "google", Scope: "claude-gpt", WindowName: "5h", Utilization: &u95, ResetsAt: &resets, Reliability: "official"},
		{Provider: "anthropic", Scope: "", WindowName: "5h", Utilization: &u40, ResetsAt: &resets, Reliability: "observed"},
	})
	if err != nil {
		t.Fatalf("UpsertConnectorQuotas: %v", err)
	}
	if len(quotas) != 3 {
		t.Fatalf("got %d quotas, want 3", len(quotas))
	}

	// 3. Top-tier level max (rank 50) needs a cited human approval for an agent.
	_, err = orchSvc.LaunchSession(ctx, agentActor, app.LaunchSessionInput{
		Machine: mach.Name,
		Level:   "max",
		Role:    "top-tier-refused",
		NewThread: &app.NewThreadSpec{
			Subject: "Agent top-tier level launch",
		},
	})
	var maxRef *domain.Refusal
	if !errors.As(err, &maxRef) || maxRef.Status != 409 || maxRef.Code != domain.CodeHumanApprovalRequired {
		t.Fatalf("expected agent requesting max without approval to get 409 %s, got %v", domain.CodeHumanApprovalRequired, err)
	}

	// 3b. --approved-by: the cited message must come from the human, in a
	// thread where the launching session participates.
	approvalPeer, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "codex", "approval-peer", "agora", now)
	if err != nil {
		t.Fatalf("create approval peer agent: %v", err)
	}
	approvalThread, err := msgSvc.CreateThread(ctx, agentActor, app.CreateThreadInput{
		Subject:      "Max level approval",
		Participants: []string{fmt.Sprintf("%s@%s", approvalPeer.Name, mach.Name)},
	})
	if err != nil {
		t.Fatalf("CreateThread for approval: %v", err)
	}
	agentMsg, err := msgSvc.PostMessage(ctx, agentActor, app.PostMessageInput{
		ThreadID: approvalThread.ID,
		Content:  "I would like the max level.",
	})
	if err != nil {
		t.Fatalf("PostMessage agent approval: %v", err)
	}
	_, err = orchSvc.LaunchSession(ctx, agentActor, app.LaunchSessionInput{
		Machine:    mach.Name,
		Level:      "max",
		Role:       "self-approved",
		ApprovedBy: agentMsg.ID,
		NewThread:  &app.NewThreadSpec{Subject: "Agent self-approved max"},
	})
	if !errors.As(err, &maxRef) || maxRef.Status != 403 || maxRef.Code != domain.CodeApprovalNotHuman {
		t.Fatalf("expected an agent-authored approval to be refused with 403 %s, got %v", domain.CodeApprovalNotHuman, err)
	}
	_, err = orchSvc.LaunchSession(ctx, agentActor, app.LaunchSessionInput{
		Machine:    mach.Name,
		Level:      "max",
		Role:       "unknown-approval",
		ApprovedBy: 999999999,
		NewThread:  &app.NewThreadSpec{Subject: "Agent max with unknown approval"},
	})
	if !errors.As(err, &maxRef) || maxRef.Status != 404 || maxRef.Code != domain.CodeApprovalNotFound {
		t.Fatalf("expected an unknown approval to be refused with 404 %s, got %v", domain.CodeApprovalNotFound, err)
	}
	// The human answers after the launcher joined the thread.
	approvalAt := clk.Advance(time.Minute)
	humanMsg, err := msgSvc.PostMessage(ctx, humanActor, app.PostMessageInput{
		ThreadID: approvalThread.ID,
		Content:  "Yes, launch it at max.",
	})
	clk.Set(now)
	if err != nil {
		t.Fatalf("PostMessage human approval: %v", err)
	}
	launcherSID := sess.ID
	approval, err := orchRepo.GetLaunchApproval(ctx, humanMsg.ID, agent.ID, &launcherSID)
	if err != nil {
		t.Fatalf("GetLaunchApproval: %v", err)
	}
	if !approval.Found || !approval.AuthorIsHuman || approval.AuthoredBySession || approval.Kind != domain.MessageKindMessage ||
		approval.AuthorUserID != user.ID || !approval.LauncherIsParticipant || !approval.LauncherJoinedBefore ||
		approval.Deleted || approval.Withdrawn || approval.AlreadyUsed {
		t.Fatalf("unexpected approval facts for the human message: %+v", approval)
	}
	if ref := domain.CheckLevelPermission(agentActor, domain.MaxRank, &approval, approvalAt); ref != nil {
		t.Fatalf("a fresh human approval must pass, got %v", ref)
	}
	// One message approves one max launch.
	agentID, sessionID := agent.ID, sess.ID
	spent, err := orchRepo.ConsumeLaunchApproval(ctx, humanMsg.ID, "spawn", nil, nil, &agentID, &sessionID, now)
	if err != nil || !spent {
		t.Fatalf("first ConsumeLaunchApproval = (%v, %v), want (true, nil)", spent, err)
	}
	spent, err = orchRepo.ConsumeLaunchApproval(ctx, humanMsg.ID, "handoff", nil, nil, &agentID, &sessionID, now)
	if err != nil || spent {
		t.Fatalf("second ConsumeLaunchApproval = (%v, %v), want (false, nil)", spent, err)
	}
	approval, err = orchRepo.GetLaunchApproval(ctx, humanMsg.ID, agent.ID, &launcherSID)
	if err != nil || !approval.AlreadyUsed {
		t.Fatalf("a spent approval must read as used, got %+v (%v)", approval, err)
	}
	if ref := domain.CheckLevelPermission(agentActor, domain.MaxRank, &approval, approvalAt); ref == nil || ref.Code != domain.CodeApprovalAlreadyUsed {
		t.Fatalf("a spent approval must be refused with %s, got %v", domain.CodeApprovalAlreadyUsed, ref)
	}

	// 4. Event-driven WaitConnectorActions woken immediately via LISTEN/NOTIFY when LaunchSession commits.
	waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
	defer waitCancel()
	waitCh := make(chan []domain.Action, 1)
	waitErrCh := make(chan error, 1)
	go func() {
		res, wErr := orchSvc.WaitConnectorActions(waitCtx, machineActor, "", 4*time.Second)
		if wErr != nil {
			waitErrCh <- wErr
			return
		}
		waitCh <- res.Actions
	}()

	// Give subscriber a brief moment to attach before publishing.
	time.Sleep(150 * time.Millisecond)

	launchRes, err := orchSvc.LaunchSession(ctx, humanActor, app.LaunchSessionInput{
		Machine: mach.Name,
		Level:   "max",
		Role:    "human-override",
		NewThread: &app.NewThreadSpec{
			Subject: "Human reserved level launch",
		},
	})
	if err != nil {
		t.Fatalf("human LaunchSession(max): %v", err)
	}
	if launchRes.ThreadID <= 0 || launchRes.Action.ID <= 0 {
		t.Fatalf("unexpected launch result: %+v", launchRes)
	}

	select {
	case wErr := <-waitErrCh:
		t.Fatalf("WaitConnectorActions error: %v", wErr)
	case acts := <-waitCh:
		if len(acts) != 1 || acts[0].ID != launchRes.Action.ID {
			t.Fatalf("WaitConnectorActions got %+v, want action %d", acts, launchRes.Action.ID)
		}
		if acts[0].State != domain.ActionStateInProgress {
			t.Fatalf("claimed action state = %s, want in_progress", acts[0].State)
		}
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for event-driven connector action delivery")
	}

	// Report action result and verify idempotency refusal on second completion.
	doneAct, err := orchSvc.ReportActionResult(ctx, machineActor, launchRes.Action.ID, app.ActionResultInput{
		State:  domain.ActionStateDone,
		Result: map[string]any{"pid": 4242},
	})
	if err != nil {
		t.Fatalf("ReportActionResult: %v", err)
	}
	if doneAct.State != domain.ActionStateDone || doneAct.FinishedAt == nil {
		t.Fatalf("expected done action with finished_at, got %+v", doneAct)
	}
	if _, err := orchSvc.ReportActionResult(ctx, machineActor, launchRes.Action.ID, app.ActionResultInput{
		State: domain.ActionStateDone,
	}); domain.HTTPStatusOf(err) != 409 {
		t.Fatalf("expected 409 on double completion, got %v", err)
	}

	// 5. TerminateSession queues a terminate action.
	termAct, err := orchSvc.TerminateSession(ctx, humanActor, sess.ID, "completed batch")
	if err != nil {
		t.Fatalf("TerminateSession: %v", err)
	}
	if termAct.Type != domain.ActionTypeSessionTerminate || termAct.TargetSessionID == nil || *termAct.TargetSessionID != sess.ID {
		t.Fatalf("unexpected terminate action: %+v", termAct)
	}

	// 6. Handoffs: create, enforce unique active handoff (409), list, and mark seen.
	ho, err := orchSvc.RequestHandoff(ctx, agentActor, sess.ID, app.RequestHandoffInput{
		Reason:       "context full",
		DelayMinutes: 5,
	})
	if err != nil {
		t.Fatalf("RequestHandoff: %v", err)
	}
	if _, err := orchSvc.RequestHandoff(ctx, agentActor, sess.ID, app.RequestHandoffInput{
		Reason: "duplicate",
	}); domain.HTTPStatusOf(err) != 409 {
		t.Fatalf("expected 409 handoff_in_progress on duplicate handoff, got %v", err)
	}

	hoList, err := orchSvc.ListUIHandoffs(ctx, humanActor, false, 20)
	if err != nil || len(hoList) != 1 || hoList[0].ID != ho.ID {
		t.Fatalf("ListUIHandoffs = %+v, err = %v", hoList, err)
	}
	seenHo, err := orchSvc.MarkHandoffSeen(ctx, humanActor, ho.ID)
	if err != nil || seenHo.SeenAt == nil {
		t.Fatalf("MarkHandoffSeen = %+v, err = %v", seenHo, err)
	}

	// 7. Out-of-credit with optional session_id: auto_switch_on_unavailable must be OFF by default.
	sid := sess.ID
	ooc, err := orchSvc.ReportOutOfCredit(ctx, machineActor, app.OutOfCreditInput{
		Provider:  "google",
		Scope:     "gemini",
		Window:    "5h",
		SessionID: &sid,
	})
	if err != nil {
		t.Fatalf("ReportOutOfCredit: %v", err)
	}
	if !ooc.Recorded || ooc.AutoSwitchEnabled || ooc.FailoverEligible {
		t.Fatalf("expected recorded=true, auto_switch=false, failover_eligible=false; got %+v", ooc)
	}

	// 8. UI model selection & tool accounts views.
	msView, err := orchSvc.GetUIModelSelection(ctx, humanActor)
	if err != nil {
		t.Fatalf("GetUIModelSelection: %v", err)
	}
	if msView.AutoSwitchOnUnavailable {
		t.Fatalf("expected auto_switch_on_unavailable=false by default")
	}
	if len(msView.Accounts) < 3 || len(msView.Levels) != 5 {
		t.Fatalf("unexpected model selection counts: accounts=%d levels=%d", len(msView.Accounts), len(msView.Levels))
	}
	for _, lv := range msView.Levels {
		if lv.Rank == domain.MaxRank && lv.Fallback != nil {
			t.Fatalf("reserved level must have nil fallback, got %+v", lv.Fallback)
		}
	}

	// 9. Batched GetDeliverySessionStates and incremental AdvanceDeliveryCursor.
	states, err := orchRepo.GetDeliverySessionStates(ctx, []int64{sess.ID, 999999999})
	if err != nil {
		t.Fatalf("GetDeliverySessionStates: %v", err)
	}
	if len(states) != 1 {
		t.Fatalf("GetDeliverySessionStates len = %d, want 1", len(states))
	}
	if st, ok := states[sess.ID]; !ok || st.SessionID != sess.ID || st.MachineID != mach.ID {
		t.Fatalf("unexpected delivery session state: %+v", st)
	}

	peerAgent, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "codex", "peer-agent", "agora", now)
	if err != nil {
		t.Fatalf("create peer agent: %v", err)
	}
	thDetail, err := msgSvc.CreateThread(ctx, agentActor, app.CreateThreadInput{
		Subject:      "Batched ack cursor verification",
		Participants: []string{fmt.Sprintf("%s@%s", peerAgent.Name, mach.Name)},
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	msg1, err := msgSvc.PostMessage(ctx, agentActor, app.PostMessageInput{
		ThreadID: thDetail.ID,
		Content:  "Initial message",
	})
	if err != nil {
		t.Fatalf("PostMessage 1: %v", err)
	}
	msg2, err := msgSvc.PostMessage(ctx, agentActor, app.PostMessageInput{
		ThreadID: thDetail.ID,
		Content:  "Second message",
	})
	if err != nil {
		t.Fatalf("PostMessage 2: %v", err)
	}

	acks1, err := orchSvc.AckConnectorDelivery(ctx, machineActor, []app.ConnectorAckInput{
		{SessionID: sess.ID, UpTo: fmt.Sprintf("%d.0", msg1.ID)},
		{SessionID: 999999999, UpTo: "1.0"},
		{SessionID: sess.ID, UpTo: "not-a-cursor"},
	})
	if err != nil {
		t.Fatalf("AckConnectorDelivery initial: %v", err)
	}
	if len(acks1) != 3 || !acks1[0].Taken || acks1[1].Taken || acks1[1].Code != "unknown" || acks1[2].Taken || acks1[2].Code != "invalid_cursor" {
		t.Fatalf("unexpected initial ack results: %+v", acks1)
	}

	// Incremental ack advancing from prevMsg > 0 to msg2.ID.
	acks2, err := orchSvc.AckConnectorDelivery(ctx, machineActor, []app.ConnectorAckInput{
		{SessionID: sess.ID, UpTo: fmt.Sprintf("%d.0", msg2.ID)},
	})
	if err != nil {
		t.Fatalf("AckConnectorDelivery incremental: %v", err)
	}
	if len(acks2) != 1 || !acks2[0].Taken || acks2[0].Cursor != fmt.Sprintf("%d.0", msg2.ID) {
		t.Fatalf("unexpected incremental ack results: %+v", acks2)
	}

	var receivedUpto int64
	if err := pool.QueryRow(ctx, `
		SELECT received_upto FROM thread_receipts WHERE session_id = $1 AND thread_id = $2
	`, sess.ID, thDetail.ID).Scan(&receivedUpto); err != nil {
		t.Fatalf("query thread_receipts: %v", err)
	}
	if receivedUpto != msg2.ID {
		t.Fatalf("thread_receipts.received_upto = %d, want %d", receivedUpto, msg2.ID)
	}

	// 10. Batched ListUserLevelOverridesByOwners via port and service.
	if err := orchRepo.UpsertUserLevelOverrides(ctx, humanActor.UserID, []domain.UserLevelOverride{
		{OwnerUserID: humanActor.UserID, Tool: "claude-code", ModelID: "claude-opus-5-5", Rank: domain.ExpertRank},
	}, nil, now); err != nil {
		t.Fatalf("UpsertUserLevelOverrides: %v", err)
	}
	byOwner, err := orchSvc.ListUserLevelOverridesByOwners(ctx, []int64{humanActor.UserID, humanActor.UserID, 999999999, 0})
	if err != nil {
		t.Fatalf("ListUserLevelOverridesByOwners: %v", err)
	}
	if len(byOwner[humanActor.UserID]) != 1 || byOwner[humanActor.UserID][0].Rank != domain.ExpertRank {
		t.Fatalf("unexpected overrides for owner %d: %+v", humanActor.UserID, byOwner[humanActor.UserID])
	}
	if len(byOwner[999999999]) != 0 {
		t.Fatalf("expected no overrides for unknown owner, got %+v", byOwner[999999999])
	}
}

// TestToolAccountAutoPickDefaultByEffectiveTier verifies #504:
// - absent auto_pick row defaults to true when effective_billing_tier == 'free', false otherwise;
// - explicit 'excluded' opts out free accounts;
// - explicit 'confirmed' remains true;
// - billing_tier_override changes effective_billing_tier and therefore the absent-row default;
// - ListToolAccountsByOwner, GetToolAccountByOwnerAndProvider, and WorkerRepo.ListOwnerToolAccounts agree.
func TestToolAccountAutoPickDefaultByEffectiveTier(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('autopick-owner', 'AutoPick Owner', 'autopick-owner@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	var freeDefaultID, freeExcludedID, paidDefaultID, paidOverriddenFreeID, freeOverriddenPaidID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'opencode', 'OpenCode Zen', 'subscription', 'free', 'opencode:zen')
		RETURNING id
	`, userID).Scan(&freeDefaultID); err != nil {
		t.Fatalf("seed free default account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'openrouter', 'OpenRouter Free', 'subscription', 'free', 'openrouter:free')
		RETURNING id
	`, userID).Scan(&freeExcludedID); err != nil {
		t.Fatalf("seed free excluded account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by)
		VALUES ($1, 'auto_pick', 'excluded', 'autopick-owner')
	`, freeExcludedID); err != nil {
		t.Fatalf("seed excluded choice: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'anthropic', 'Claude Pro', 'subscription', 'paid', 'anthropic:pro')
		RETURNING id
	`, userID).Scan(&paidDefaultID); err != nil {
		t.Fatalf("seed paid default account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, billing_tier_override, key)
		VALUES ($1, 'cursor', 'Cursor Overridden Free', 'subscription', 'paid', 'free', 'cursor:ov-free')
		RETURNING id
	`, userID).Scan(&paidOverriddenFreeID); err != nil {
		t.Fatalf("seed paid->free account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, billing_tier_override, key)
		VALUES ($1, 'mistral', 'Mistral Overridden Paid', 'subscription', 'free', 'paid', 'mistral:ov-paid')
		RETURNING id
	`, userID).Scan(&freeOverriddenPaidID); err != nil {
		t.Fatalf("seed free->paid account: %v", err)
	}

	want := map[int64]bool{
		freeDefaultID:        true,
		freeExcludedID:       false,
		paidDefaultID:        false,
		paidOverriddenFreeID: true,
		freeOverriddenPaidID: false,
	}

	orch := postgres.NewOrchestrationRepo(pool)
	accs, err := orch.ListToolAccountsByOwner(ctx, userID)
	if err != nil {
		t.Fatalf("ListToolAccountsByOwner: %v", err)
	}
	if len(accs) != len(want) {
		t.Fatalf("ListToolAccountsByOwner len = %d, want %d", len(accs), len(want))
	}
	for _, a := range accs {
		if a.AutoPick != want[a.ID] {
			t.Errorf("ListToolAccountsByOwner account %s (id=%d): AutoPick = %v, want %v", a.Provider, a.ID, a.AutoPick, want[a.ID])
		}
	}

	// Verify GetToolAccountByOwnerAndProvider matches for each provider.
	for _, tc := range []struct {
		provider string
		want     bool
	}{
		{"opencode", true},
		{"openrouter", false},
		{"anthropic", false},
		{"cursor", true},
		{"mistral", false},
	} {
		got, err := orch.GetToolAccountByOwnerAndProvider(ctx, userID, tc.provider)
		if err != nil {
			t.Fatalf("GetToolAccountByOwnerAndProvider(%q): %v", tc.provider, err)
		}
		if got.AutoPick != tc.want {
			t.Errorf("GetToolAccountByOwnerAndProvider(%q): AutoPick = %v, want %v", tc.provider, got.AutoPick, tc.want)
		}
	}

	// Verify WorkerRepo.ListOwnerToolAccounts matches.
	worker := postgres.NewWorkerRepo(pool)
	wAccs, err := worker.ListOwnerToolAccounts(ctx, userID)
	if err != nil {
		t.Fatalf("ListOwnerToolAccounts: %v", err)
	}
	for _, a := range wAccs {
		if a.AutoPick != want[a.ID] {
			t.Errorf("ListOwnerToolAccounts account %s (id=%d): AutoPick = %v, want %v", a.Provider, a.ID, a.AutoPick, want[a.ID])
		}
	}
}

func TestOutOfCreditAndLookupPreferActiveMachineBoundAccount(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, bus, clk)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login: "ooc_owner", DisplayName: "OOC Owner", Email: "ooc@example.test", PlatformAdmin: true, State: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	m1, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "box-1", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create m1: %v", err)
	}
	m2, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "box-2", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create m2: %v", err)
	}
	mRetired, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "box-old", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create mRetired: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE machines SET retired_at = $1 WHERE id = $2`, now, mRetired.ID); err != nil {
		t.Fatalf("retire mRetired: %v", err)
	}

	// 1. xai: older unbound orphan + newer active account bound on m1.
	xaiOrphan, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "xai", Label: "Grok Legacy", Type: "subscription", Key: "xai:legacy",
	})
	if err != nil {
		t.Fatalf("upsert xaiOrphan: %v", err)
	}
	xaiActive, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "xai", Label: "Grok Active", Type: "subscription", Key: "xai:active",
	})
	if err != nil {
		t.Fatalf("upsert xaiActive: %v", err)
	}
	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: m1.ID, Tool: "grok", ToolAccountID: &xaiActive.ID, MeasuredAt: &now,
	}); err != nil {
		t.Fatalf("upsert m1 grok installation: %v", err)
	}

	gotXAI, err := orchRepo.GetToolAccountByOwnerAndProvider(ctx, user.ID, "xai")
	if err != nil {
		t.Fatalf("GetToolAccountByOwnerAndProvider(xai): %v", err)
	}
	if gotXAI.ID != xaiActive.ID {
		t.Fatalf("GetToolAccountByOwnerAndProvider(xai) = id %d, want active id %d (orphan id %d)", gotXAI.ID, xaiActive.ID, xaiOrphan.ID)
	}

	m1Actor := domain.Actor{Kind: domain.ActorMachine, UserID: user.ID, MachineID: m1.ID, MachineName: m1.Name}
	m2Actor := domain.Actor{Kind: domain.ActorMachine, UserID: user.ID, MachineID: m2.ID, MachineName: m2.Name}

	if _, err := orchSvc.ReportOutOfCredit(ctx, m1Actor, app.OutOfCreditInput{
		Provider: "xai", Tool: "grok", Window: "5h",
	}); err != nil {
		t.Fatalf("ReportOutOfCredit(m1, xai): %v", err)
	}

	// Even when m2 (which has no xai installation) reports xai OOC, tier 2 picks xaiActive.
	if _, err := orchSvc.ReportOutOfCredit(ctx, m2Actor, app.OutOfCreditInput{
		Provider: "xai", Window: "week",
	}); err != nil {
		t.Fatalf("ReportOutOfCredit(m2, xai): %v", err)
	}

	quotas, err := orchRepo.ListQuotasByOwner(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListQuotasByOwner: %v", err)
	}
	xaiActiveWindows := 0
	for _, q := range quotas {
		if q.ToolAccountID == xaiOrphan.ID {
			t.Fatalf("out_of_credit quota leaked onto orphan account %d: %+v", xaiOrphan.ID, q)
		}
		if q.ToolAccountID == xaiActive.ID && q.Source == "out_of_credit" {
			xaiActiveWindows++
		}
	}
	if xaiActiveWindows != 2 {
		t.Fatalf("expected 2 out_of_credit quotas on xaiActive (%d), got %d", xaiActive.ID, xaiActiveWindows)
	}

	// Ensure orphan row is preserved in DB (Rule 5: no silent history destruction).
	allAccs, err := orchRepo.ListToolAccountsByOwner(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListToolAccountsByOwner: %v", err)
	}
	foundOrphan := false
	for _, a := range allAccs {
		if a.ID == xaiOrphan.ID {
			foundOrphan = true
		}
	}
	if !foundOrphan {
		t.Fatalf("expected legacy orphan account %d to remain in database", xaiOrphan.ID)
	}

	// 2. anthropic: m1 bound to older account, m2 bound to newer account via installation_accounts.
	//    Reporting from m2 must target m2's account (tier 1), not m1's older account.
	anth1, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "anthropic", Label: "Claude M1", Type: "subscription", Key: "anthropic:m1",
	})
	if err != nil {
		t.Fatalf("upsert anth1: %v", err)
	}
	anth2, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "anthropic", Label: "Claude M2", Type: "subscription", Key: "anthropic:m2",
	})
	if err != nil {
		t.Fatalf("upsert anth2: %v", err)
	}
	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: m1.ID, Tool: "claude-code", ToolAccountID: &anth1.ID, MeasuredAt: &now,
	}); err != nil {
		t.Fatalf("upsert m1 claude installation: %v", err)
	}
	m2Inst, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: m2.ID, Tool: "claude-code", MeasuredAt: &now,
	})
	if err != nil {
		t.Fatalf("upsert m2 claude installation: %v", err)
	}
	availTrue := true
	if err := orchRepo.UpsertInstallationAccount(ctx, domain.InstallationAccount{
		InstallationID: m2Inst.ID, ToolAccountID: anth2.ID, Available: &availTrue, Status: "ready", MeasuredAt: &now,
	}); err != nil {
		t.Fatalf("upsert m2 installation_account: %v", err)
	}

	if _, err := orchSvc.ReportOutOfCredit(ctx, m2Actor, app.OutOfCreditInput{
		Provider: "anthropic", Tool: "claude-code", Window: "5h",
	}); err != nil {
		t.Fatalf("ReportOutOfCredit(m2, anthropic): %v", err)
	}
	quotas, err = orchRepo.ListQuotasByOwner(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListQuotasByOwner after anthropic OOC: %v", err)
	}
	foundAnth2 := false
	for _, q := range quotas {
		if q.ToolAccountID == anth1.ID {
			t.Fatalf("m2 OOC must not write onto m1 account %d", anth1.ID)
		}
		if q.ToolAccountID == anth2.ID && q.Source == "out_of_credit" {
			foundAnth2 = true
		}
	}
	if !foundAnth2 {
		t.Fatalf("expected out_of_credit quota on m2-bound account %d", anth2.ID)
	}

	// 3. openai: older account bound only to retired machine, newer account bound to active machine.
	oaiRetired, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "openai", Label: "OpenAI Retired", Type: "subscription", Key: "openai:retired",
	})
	if err != nil {
		t.Fatalf("upsert oaiRetired: %v", err)
	}
	oaiActive, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "openai", Label: "OpenAI Active", Type: "subscription", Key: "openai:active",
	})
	if err != nil {
		t.Fatalf("upsert oaiActive: %v", err)
	}
	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: mRetired.ID, Tool: "codex", ToolAccountID: &oaiRetired.ID, MeasuredAt: &now,
	}); err != nil {
		t.Fatalf("upsert retired installation: %v", err)
	}
	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: m1.ID, Tool: "codex", ToolAccountID: &oaiActive.ID, MeasuredAt: &now,
	}); err != nil {
		t.Fatalf("upsert active codex installation: %v", err)
	}
	gotOAI, err := orchRepo.GetToolAccountByOwnerAndProvider(ctx, user.ID, "openai")
	if err != nil {
		t.Fatalf("GetToolAccountByOwnerAndProvider(openai): %v", err)
	}
	if gotOAI.ID != oaiActive.ID {
		t.Fatalf("GetToolAccountByOwnerAndProvider(openai) = id %d, want active id %d (retired id %d)", gotOAI.ID, oaiActive.ID, oaiRetired.ID)
	}

	// 4. mistral: only an unbound orphan exists -> tier 3 fallback returns it.
	mistralOrphan, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: user.ID, Provider: "mistral", Label: "Mistral Orphan", Type: "subscription", Key: "mistral:orphan",
	})
	if err != nil {
		t.Fatalf("upsert mistralOrphan: %v", err)
	}
	gotMistral, err := orchRepo.GetToolAccountByOwnerAndProvider(ctx, user.ID, "mistral")
	if err != nil {
		t.Fatalf("GetToolAccountByOwnerAndProvider(mistral): %v", err)
	}
	if gotMistral.ID != mistralOrphan.ID {
		t.Fatalf("GetToolAccountByOwnerAndProvider(mistral) = id %d, want orphan id %d", gotMistral.ID, mistralOrphan.ID)
	}
	if _, err := orchSvc.ReportOutOfCredit(ctx, m1Actor, app.OutOfCreditInput{
		Provider: "mistral", Window: "5h",
	}); err != nil {
		t.Fatalf("ReportOutOfCredit(m1, mistral): %v", err)
	}
	quotas, err = orchRepo.ListQuotasByOwner(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListQuotasByOwner after mistral OOC: %v", err)
	}
	foundMistral := false
	for _, q := range quotas {
		if q.ToolAccountID == mistralOrphan.ID && q.Source == "out_of_credit" {
			foundMistral = true
		}
	}
	if !foundMistral {
		t.Fatalf("expected fallback out_of_credit quota on mistralOrphan %d", mistralOrphan.ID)
	}
}
