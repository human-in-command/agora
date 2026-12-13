package postgres_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestWorkerRepoMultiAccountHydrationAndCooldownPG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login:       "worker_multi_owner",
		DisplayName: "Worker Multi Owner",
		Email:       "worker-multi@example.test",
		State:       "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID,
		Name:        "host-multi",
		Kind:        "machine",
		CreatedAt:   now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}

	var primaryAccountID, secondaryAccountID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key, created_at)
		VALUES ($1, 'opencode', 'Opencode Primary', 'subscription', 'paid', 'oc-primary', $2)
		RETURNING id
	`, user.ID, now).Scan(&primaryAccountID); err != nil {
		t.Fatalf("insert primary tool_account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key, created_at)
		VALUES ($1, 'openrouter', 'OpenRouter Free', 'subscription', 'free', 'or-free', $2)
		RETURNING id
	`, user.ID, now).Scan(&secondaryAccountID); err != nil {
		t.Fatalf("insert secondary tool_account: %v", err)
	}

	var instID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, capabilities, measured_at)
		VALUES ($1, 'opencode', '1.2.0', $2, '{"state":"confirmed"}'::jsonb, $3)
		RETURNING id
	`, mach.ID, primaryAccountID, now).Scan(&instID); err != nil {
		t.Fatalf("insert installation: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installation_accounts (installation_id, tool_account_id, models, measured_at)
		VALUES
			($1, $2, '["opencode/big-pickle"]'::jsonb, $4),
			($1, $3, '["openrouter/openrouter/free"]'::jsonb, $4)
	`, instID, primaryAccountID, secondaryAccountID, now); err != nil {
		t.Fatalf("insert installation_accounts: %v", err)
	}

	// 1. ListOwnerInstallations must hydrate installation_accounts.
	insts, err := workerRepo.ListOwnerInstallations(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListOwnerInstallations: %v", err)
	}
	if len(insts) != 1 {
		t.Fatalf("len(ListOwnerInstallations) = %d, want 1", len(insts))
	}
	if len(insts[0].Accounts) != 2 {
		t.Fatalf("hydrated Accounts = %+v, want 2 rows", insts[0].Accounts)
	}
	seenAccs := make(map[int64]bool, 2)
	for _, ia := range insts[0].Accounts {
		seenAccs[ia.ToolAccountID] = true
	}
	if !seenAccs[primaryAccountID] || !seenAccs[secondaryAccountID] {
		t.Fatalf("hydrated account IDs = %+v, want %d and %d", seenAccs, primaryAccountID, secondaryAccountID)
	}

	// 2. CreateWorkerAction persists TargetToolAccountID and ListRecentCreditSwitches
	// attributes cooldown via COALESCE(act.target_tool_account_id, inst.tool_account_id).
	agent, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "opencode", "worker-opencode", "agora", now)
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	sess, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID:   agent.ID,
		Code:      "mc001",
		Adapter:   "opencode",
		WakeMode:  "push",
		StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET tool_account_id = $1 WHERE id = $2`, secondaryAccountID, sess.ID); err != nil {
		t.Fatalf("set session tool_account_id: %v", err)
	}

	// ListOpenSessionsForArbitration exposes the open session's tool_account_id for LocalUnavailableOf.
	arbSessions, err := workerRepo.ListOpenSessionsForArbitration(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListOpenSessionsForArbitration: %v", err)
	}
	if len(arbSessions) != 1 || arbSessions[0].ToolAccountID == nil || *arbSessions[0].ToolAccountID != secondaryAccountID {
		t.Fatalf("ListOpenSessionsForArbitration = %+v, want 1 session with tool_account_id=%d", arbSessions, secondaryAccountID)
	}

	paramsSecondary, _ := json.Marshal(map[string]any{
		"tool":                          "opencode",
		"model":                         domain.OpenRouterFreeRouter,
		domain.HandoffParamCreditSwitch: true,
	})
	actSecondary, err := workerRepo.CreateWorkerAction(ctx, domain.Action{
		Type:                 domain.ActionTypeSessionSpawn,
		TargetInstallationID: &instID,
		TargetToolAccountID:  &secondaryAccountID,
		RequesterKind:        "operator",
		RequesterHandle:      "Agora",
		Depth:                1,
		State:                domain.ActionStateRequested,
		Parameters:           paramsSecondary,
		RequestedAt:          now.Add(-2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateWorkerAction (secondary): %v", err)
	}
	if actSecondary.TargetToolAccountID == nil || *actSecondary.TargetToolAccountID != secondaryAccountID {
		t.Fatalf("actSecondary.TargetToolAccountID = %v, want %d", actSecondary.TargetToolAccountID, secondaryAccountID)
	}
	dueAt := now.Add(13 * time.Minute)
	depAt := now.Add(-2 * time.Minute)
	hSecondary, err := workerRepo.CreateAutoHandoff(ctx, domain.Handoff{
		SessionID:       sess.ID,
		AgentID:         agent.ID,
		State:           domain.HandoffStateNote,
		RequesterKind:   "operator",
		RequesterHandle: "Agora",
		OwnerUserID:     &user.ID,
		Parameters:      paramsSecondary,
		HandoffNote:     "switch to secondary",
		RequestedAt:     now.Add(-2 * time.Minute),
		DueAt:           &dueAt,
		DepositedAt:     &depAt,
		TriggerKind:     "auto",
	})
	if err != nil {
		t.Fatalf("CreateAutoHandoff (secondary): %v", err)
	}
	ok, err := workerRepo.UpdateHandoffRescueLaunch(ctx, hSecondary.ID, "switch to secondary", actSecondary.ID, now.Add(-2*time.Minute))
	if err != nil || !ok {
		t.Fatalf("UpdateHandoffRescueLaunch (secondary): ok=%v err=%v", ok, err)
	}

	recent, err := workerRepo.ListRecentCreditSwitches(ctx, user.ID, now.Add(-domain.CreditTargetCooldown))
	if err != nil {
		t.Fatalf("ListRecentCreditSwitches (secondary): %v", err)
	}
	if len(recent) != 1 || recent[0].TargetProvider != "openrouter" {
		t.Fatalf("ListRecentCreditSwitches = %+v, want 1 switch targeting openrouter (not primary opencode)", recent)
	}

	// 3. When act.target_tool_account_id is NULL, COALESCE falls back to inst.tool_account_id.
	sess2, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID:   agent.ID,
		Code:      "mc002",
		Adapter:   "opencode",
		WakeMode:  "push",
		StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create session 2: %v", err)
	}
	actPrimaryFallback, err := workerRepo.CreateWorkerAction(ctx, domain.Action{
		Type:                 domain.ActionTypeSessionSpawn,
		TargetInstallationID: &instID,
		TargetToolAccountID:  nil,
		RequesterKind:        "operator",
		RequesterHandle:      "Agora",
		Depth:                1,
		State:                domain.ActionStateRequested,
		Parameters:           paramsSecondary,
		RequestedAt:          now.Add(-1 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateWorkerAction (nil target account): %v", err)
	}
	hFallback, err := workerRepo.CreateAutoHandoff(ctx, domain.Handoff{
		SessionID:       sess2.ID,
		AgentID:         agent.ID,
		State:           domain.HandoffStateNote,
		RequesterKind:   "operator",
		RequesterHandle: "Agora",
		OwnerUserID:     &user.ID,
		Parameters:      paramsSecondary,
		HandoffNote:     "legacy fallback",
		RequestedAt:     now.Add(-1 * time.Minute),
		DueAt:           &dueAt,
		DepositedAt:     &depAt,
		TriggerKind:     "auto",
	})
	if err != nil {
		t.Fatalf("CreateAutoHandoff (fallback): %v", err)
	}
	ok, err = workerRepo.UpdateHandoffRescueLaunch(ctx, hFallback.ID, "legacy fallback", actPrimaryFallback.ID, now.Add(-1*time.Minute))
	if err != nil || !ok {
		t.Fatalf("UpdateHandoffRescueLaunch (fallback): ok=%v err=%v", ok, err)
	}

	recentBoth, err := workerRepo.ListRecentCreditSwitches(ctx, user.ID, now.Add(-domain.CreditTargetCooldown))
	if err != nil {
		t.Fatalf("ListRecentCreditSwitches (both): %v", err)
	}
	if len(recentBoth) != 2 || recentBoth[0].TargetProvider != "opencode" || recentBoth[1].TargetProvider != "openrouter" {
		t.Fatalf("ListRecentCreditSwitches = %+v, want [opencode, openrouter]", recentBoth)
	}
}
