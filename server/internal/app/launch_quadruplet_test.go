package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func TestLaunchAndHandoffResolveSecondaryAccountFromInstallationModels(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	zenID, localID, or1ID, or2ID := int64(10), int64(20), int64(30), int64(31)
	high, low := 80.0, 12.0

	orchRepo := &lot1aOrchRepo{
		installations: []domain.Installation{
			{
				ID:            1,
				MachineID:     10,
				MachineName:   "devbox",
				Tool:          "opencode",
				ToolAccountID: &zenID,
				Capabilities:  []byte(`{"models":["opencode/zen-free","localbox/qwen-35b","openrouter/openrouter/free"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 1, ToolAccountID: zenID, Models: []byte(`["opencode/zen-free"]`)},
					{InstallationID: 1, ToolAccountID: localID, Models: []byte(`["localbox/qwen-35b"]`)},
					{InstallationID: 1, ToolAccountID: or1ID, Models: []byte(`["openrouter/openrouter/free"]`)},
					{InstallationID: 1, ToolAccountID: or2ID, Models: []byte(`["openrouter/openrouter/free"]`)},
				},
			},
		},
		toolAccounts: []domain.ToolAccount{
			{ID: zenID, OwnerUserID: 1, Provider: "opencode", Label: "OpenCode Zen", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "opencode:zen"},
			{ID: localID, OwnerUserID: 1, Provider: "localbox", Label: "Local Box", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal, Key: "localbox:main"},
			{ID: or1ID, OwnerUserID: 1, Provider: "openrouter", Label: "OpenRouter A", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "openrouter:a"},
			{ID: or2ID, OwnerUserID: 1, Provider: "openrouter", Label: "OpenRouter B", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "openrouter:b"},
		},
		quotas: []domain.QuotaWindow{
			{ToolAccountID: or1ID, WindowName: "day", Utilization: &high, MeasuredAt: now},
			{ToolAccountID: or2ID, WindowName: "day", Utilization: &low, MeasuredAt: now},
		},
	}
	machines := &lot1aMachineRepo{machines: map[string]domain.Machine{
		"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"},
	}}
	sessions := &lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{
		501: {
			Session:     domain.Session{ID: 501, AgentID: 11, Code: "s501q", Adapter: "opencode", LastSeenAt: now},
			AgentName:   "dev",
			AgentType:   "opencode",
			MachineID:   10,
			MachineName: "devbox",
			OwnerUserID: 1,
		},
	}}
	svc := NewOrchestrationService(stubTxManager{}, orchRepo, machines, sessions, nil, &recordingEventBus{}, &stubClock{now: now})
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}

	// 1. Spawn without --tool when --model is named is refused with 422.
	_, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Model:   "localbox/qwen-35b",
		Role:    "Worker",
	})
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.HTTPStatus() != http.StatusUnprocessableEntity || ref.Code != apiv3.CodeInvalidField {
		t.Fatalf("spawn without tool: got %v, want 422 invalid_field", err)
	}

	// 2. Spawn with --tool opencode --model localbox/qwen-35b records localID (never zenID).
	res, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Tool:    "opencode",
		Model:   "localbox/qwen-35b",
		Role:    "Worker",
	})
	if err != nil {
		t.Fatalf("spawn localbox model: %v", err)
	}
	if res.Action.TargetToolAccountID == nil || *res.Action.TargetToolAccountID != localID {
		t.Fatalf("spawn TargetToolAccountID = %v, want %d (localbox, not zen %d)", res.Action.TargetToolAccountID, localID, zenID)
	}
	var params map[string]any
	_ = json.Unmarshal(res.Action.Parameters, &params)
	if params["provider"] != "localbox" {
		t.Fatalf("spawn params provider = %v, want localbox", params["provider"])
	}

	// 3. Spawn with two accounts of the same provider picks the one with more margin (or2ID).
	resOR, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Tool:    "opencode",
		Model:   domain.OpenRouterFreeRouter,
		Role:    "Router",
	})
	if err != nil {
		t.Fatalf("spawn openrouter model: %v", err)
	}
	if resOR.Action.TargetToolAccountID == nil || *resOR.Action.TargetToolAccountID != or2ID {
		t.Fatalf("openrouter TargetToolAccountID = %v, want %d (more margin)", resOR.Action.TargetToolAccountID, or2ID)
	}

	// 4. Handoff with out-of-catalog model is refused with available models listed.
	_, err = svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{
		Tool:   "opencode",
		Model:  "missing/model",
		Reason: "switch model",
	})
	ref = nil
	if !errors.As(err, &ref) || ref.HTTPStatus() != http.StatusUnprocessableEntity {
		t.Fatalf("handoff unknown model: got %v, want 422 refusal", err)
	}
	if !strings.Contains(ref.Why, "localbox/qwen-35b") || !strings.Contains(ref.Why, "opencode/zen-free") {
		t.Fatalf("handoff refusal must list available models, got: %q", ref.Why)
	}

	// 5. Handoff with immediate note resolves secondary account (localID), never zenID.
	_, err = svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{
		Tool:        "opencode",
		Model:       "localbox/qwen-35b",
		Reason:      "switch to local",
		HandoffNote: "Continue work on local model.",
	})
	if err != nil {
		t.Fatalf("handoff to localbox model: %v", err)
	}
	lastAct := orchRepo.createdActions[len(orchRepo.createdActions)-1]
	if lastAct.TargetToolAccountID == nil || *lastAct.TargetToolAccountID != localID {
		t.Fatalf("handoff spawn action TargetToolAccountID = %v, want %d", lastAct.TargetToolAccountID, localID)
	}
}

func TestCreditFailoverResolvesSameProviderAccountWithMostMargin(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	repo, eph := failoverScenario(now)
	primaryID, or1ID, or2ID := int64(10), int64(11), int64(12)
	repo.creditSess[1][0].Adapter = "opencode"
	repo.creditSess[1][0].AgentType = "opencode"
	repo.creditSess[1][0].ToolAccountID = &primaryID
	repo.creditSess[1][0].Model = "opencode/muse-ember-1.1-free"
	repo.creditSess[1][0].CWD = "/srv/repo"
	repo.choices = map[int64][]domain.InventoryChoice{5: nonZDRRepoChoices(5, "/srv/repo")}
	repo.accounts[1] = []domain.ToolAccount{
		{ID: primaryID, OwnerUserID: 1, Provider: "opencode", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "oc1"},
		{ID: or1ID, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "or1", AutoPick: true},
		{ID: or2ID, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "or2", AutoPick: true},
	}
	full, busy, room := 100.0, 75.0, 10.0
	repo.quotas[1] = []domain.QuotaWindow{
		{ToolAccountID: primaryID, WindowName: "5h", Utilization: &full, MeasuredAt: now},
		{ToolAccountID: or1ID, WindowName: "5h", Utilization: &busy, MeasuredAt: now},
		{ToolAccountID: or2ID, WindowName: "5h", Utilization: &room, MeasuredAt: now},
	}
	repo.installations[1] = []domain.Installation{{
		ID:            11,
		MachineID:     5,
		Tool:          "opencode",
		ToolAccountID: &primaryID,
		Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["opencode/muse-ember-1.1-free","` + domain.OpenRouterFreeRouter + `"]}`),
		Accounts: []domain.InstallationAccount{
			{InstallationID: 11, ToolAccountID: primaryID, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
			{InstallationID: 11, ToolAccountID: or1ID, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
			{InstallationID: 11, ToolAccountID: or2ID, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
		},
	}}

	svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
	if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("RunCreditFailoverTick: %v", err)
	}
	if len(repo.actions) != 1 {
		t.Fatalf("actions = %d, want 1", len(repo.actions))
	}
	if repo.actions[0].TargetToolAccountID == nil || *repo.actions[0].TargetToolAccountID != or2ID {
		t.Fatalf("failover TargetToolAccountID = %v, want %d (more margin than %d)", repo.actions[0].TargetToolAccountID, or2ID, or1ID)
	}
}
