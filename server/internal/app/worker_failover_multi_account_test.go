package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"agora/server/internal/domain"
)

type failoverMultiAccountRepo struct {
	*failoverStubWorkerRepo
	openArbSessions map[int64][]domain.ArbitrationSession
}

func (r *failoverMultiAccountRepo) ListOpenSessionsForArbitration(_ context.Context, ownerID int64) ([]domain.ArbitrationSession, error) {
	return r.openArbSessions[ownerID], nil
}

func nonZDRRepoChoices(machineID int64, cwd string) []domain.InventoryChoice {
	return []domain.InventoryChoice{
		{
			MachineID: machineID,
			Kind:      domain.ChoiceKindRepository,
			Key:       cwd,
			State:     domain.ChoiceStateConfirmed,
		},
		{
			MachineID: machineID,
			Kind:      domain.ChoiceKindRepositoryZDR,
			Key:       cwd,
			State:     domain.ChoiceStateExcluded,
		},
	}
}

func TestCreditFailoverArbiterInputs(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("AccountTiers prioritizes free tier over lower-utilization paid tier", func(t *testing.T) {
		repo, eph := failoverScenario(now)
		repo.creditSess[1][0].Model = "claude-haiku-5-5"
		repo.creditSess[1][0].Reasoning = "high"
		repo.creditSess[1][0].CWD = "/srv/repo"
		repo.choices = map[int64][]domain.InventoryChoice{5: nonZDRRepoChoices(5, "/srv/repo")}

		full, paidUtil, freeUtil := 100.0, 5.0, 25.0
		zaiID, orID := int64(3), int64(11)
		repo.accounts[1] = []domain.ToolAccount{
			{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "a1"},
			{ID: zaiID, OwnerUserID: 1, Provider: "zai", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "z1"},
			{ID: orID, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "or1", AutoPick: true},
		}
		repo.quotas[1] = []domain.QuotaWindow{
			{ToolAccountID: 1, WindowName: "5h", Utilization: &full, MeasuredAt: now},
			{ToolAccountID: zaiID, WindowName: "5h", Utilization: &paidUtil, MeasuredAt: now},
			{ToolAccountID: orID, WindowName: "5h", Utilization: &freeUtil, MeasuredAt: now},
		}
		repo.installations[1] = []domain.Installation{
			{
				ID:            10,
				MachineID:     5,
				Tool:          "zcode",
				ToolAccountID: &zaiID,
				Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["glm-5.3"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 10, ToolAccountID: zaiID, Models: []byte(`["glm-5.3"]`)},
				},
			},
			{
				ID:            11,
				MachineID:     5,
				Tool:          "opencode",
				ToolAccountID: &orID,
				Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["` + domain.OpenRouterFreeRouter + `"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 11, ToolAccountID: orID, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
				},
			},
		}

		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 1 {
			t.Fatalf("actions = %d, want 1", len(repo.actions))
		}
		var params map[string]any
		if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
			t.Fatalf("unmarshal params: %v", err)
		}
		if params["tool"] != "opencode" || params["model"] != domain.OpenRouterFreeRouter {
			t.Fatalf("picked %v/%v, want opencode/%s (free tier over paid)", params["tool"], params["model"], domain.OpenRouterFreeRouter)
		}
		if repo.actions[0].TargetToolAccountID == nil || *repo.actions[0].TargetToolAccountID != orID {
			t.Fatalf("TargetToolAccountID = %v, want %d", repo.actions[0].TargetToolAccountID, orID)
		}
	})

	t.Run("QuotaPaused skips paused free-tier provider and falls back to paid", func(t *testing.T) {
		repo, eph := failoverScenario(now)
		repo.creditSess[1][0].Model = "claude-haiku-5-5"
		repo.creditSess[1][0].Reasoning = "high"
		repo.creditSess[1][0].CWD = "/srv/repo"
		repo.choices = map[int64][]domain.InventoryChoice{5: nonZDRRepoChoices(5, "/srv/repo")}

		full, paidUtil, freeUtil := 100.0, 5.0, 25.0
		zaiID, orID := int64(3), int64(11)
		backoffCaps := json.RawMessage(`{"backoff":{"until":"` + now.Add(15*time.Minute).Format(time.RFC3339) + `"}}`)
		repo.accounts[1] = []domain.ToolAccount{
			{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "a1"},
			{ID: zaiID, OwnerUserID: 1, Provider: "zai", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "z1"},
			{ID: orID, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "or1", AutoPick: true, Capabilities: backoffCaps},
		}
		repo.quotas[1] = []domain.QuotaWindow{
			{ToolAccountID: 1, WindowName: "5h", Utilization: &full, MeasuredAt: now},
			{ToolAccountID: zaiID, WindowName: "5h", Utilization: &paidUtil, MeasuredAt: now},
			{ToolAccountID: orID, WindowName: "5h", Utilization: &freeUtil, MeasuredAt: now},
		}
		repo.installations[1] = []domain.Installation{
			{
				ID:            10,
				MachineID:     5,
				Tool:          "zcode",
				ToolAccountID: &zaiID,
				Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["glm-5.3"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 10, ToolAccountID: zaiID, Models: []byte(`["glm-5.3"]`)},
				},
			},
			{
				ID:            11,
				MachineID:     5,
				Tool:          "opencode",
				ToolAccountID: &orID,
				Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["` + domain.OpenRouterFreeRouter + `"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 11, ToolAccountID: orID, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
				},
			},
		}

		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 1 {
			t.Fatalf("actions = %d, want 1", len(repo.actions))
		}
		var params map[string]any
		if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
			t.Fatalf("unmarshal params: %v", err)
		}
		if params["tool"] != "zcode" || params["model"] != "glm-5.3" {
			t.Fatalf("picked %v/%v, want zcode/glm-5.3 (paused free skipped)", params["tool"], params["model"])
		}
		if repo.actions[0].TargetToolAccountID == nil || *repo.actions[0].TargetToolAccountID != zaiID {
			t.Fatalf("TargetToolAccountID = %v, want %d", repo.actions[0].TargetToolAccountID, zaiID)
		}
	})

	t.Run("LocalUnavailable respects local capacity and active session slots", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			activeOnLocal bool
			wantTool      string
			wantModel     string
			wantAccountID int64
		}{
			{
				name:          "local with free slot wins over paid",
				activeOnLocal: false,
				wantTool:      "opencode",
				wantModel:     domain.OpenRouterFreeRouter,
				wantAccountID: 11,
			},
			{
				name:          "local at max_slots falls back to paid",
				activeOnLocal: true,
				wantTool:      "zcode",
				wantModel:     "glm-5.3",
				wantAccountID: 3,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				baseRepo, eph := failoverScenario(now)
				baseRepo.creditSess[1][0].Model = "claude-haiku-5-5"
				baseRepo.creditSess[1][0].Reasoning = "high"
				baseRepo.creditSess[1][0].CWD = "/srv/repo"
				baseRepo.choices = map[int64][]domain.InventoryChoice{5: nonZDRRepoChoices(5, "/srv/repo")}

				full, paidUtil, localUtil := 100.0, 5.0, 25.0
				zaiID, localID := int64(3), int64(11)
				maxSlots, avail := 1, true
				baseRepo.accounts[1] = []domain.ToolAccount{
					{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "a1"},
					{ID: zaiID, OwnerUserID: 1, Provider: "zai", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "z1"},
					{ID: localID, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal, Key: "loc1"},
				}
				baseRepo.quotas[1] = []domain.QuotaWindow{
					{ToolAccountID: 1, WindowName: "5h", Utilization: &full, MeasuredAt: now},
					{ToolAccountID: zaiID, WindowName: "5h", Utilization: &paidUtil, MeasuredAt: now},
					{ToolAccountID: localID, WindowName: "5h", Utilization: &localUtil, MeasuredAt: now},
				}
				baseRepo.installations[1] = []domain.Installation{
					{
						ID:            10,
						MachineID:     5,
						Tool:          "zcode",
						ToolAccountID: &zaiID,
						Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["glm-5.3"]}`),
						Accounts: []domain.InstallationAccount{
							{InstallationID: 10, ToolAccountID: zaiID, Models: []byte(`["glm-5.3"]`)},
						},
					},
					{
						ID:            11,
						MachineID:     5,
						Tool:          "opencode",
						ToolAccountID: &localID,
						Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["` + domain.OpenRouterFreeRouter + `"]}`),
						Accounts: []domain.InstallationAccount{
							{
								InstallationID: 11,
								ToolAccountID:  localID,
								Models:         []byte(`["` + domain.OpenRouterFreeRouter + `"]`),
								MaxSlots:       &maxSlots,
								Available:      &avail,
								Status:         "ready",
							},
						},
					},
				}

				repo := &failoverMultiAccountRepo{failoverStubWorkerRepo: baseRepo}
				if tc.activeOnLocal {
					repo.openArbSessions = map[int64][]domain.ArbitrationSession{
						1: {{SessionID: 999, MachineID: 5, ToolAccountID: &localID}},
					}
				}

				svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
				if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
					t.Fatalf("RunCreditFailoverTick: %v", err)
				}
				if len(baseRepo.actions) != 1 {
					t.Fatalf("actions = %d, want 1", len(baseRepo.actions))
				}
				var params map[string]any
				if err := json.Unmarshal(baseRepo.actions[0].Parameters, &params); err != nil {
					t.Fatalf("unmarshal params: %v", err)
				}
				if params["tool"] != tc.wantTool || params["model"] != tc.wantModel {
					t.Fatalf("picked %v/%v, want %s/%s", params["tool"], params["model"], tc.wantTool, tc.wantModel)
				}
				if baseRepo.actions[0].TargetToolAccountID == nil || *baseRepo.actions[0].TargetToolAccountID != tc.wantAccountID {
					t.Fatalf("TargetToolAccountID = %v, want %d", baseRepo.actions[0].TargetToolAccountID, tc.wantAccountID)
				}
			})
		}
	})
}

func TestCreditFailoverIntraToolMultiAccount(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	setupOpencodeMultiAccount := func() (*failoverStubWorkerRepo, *failoverStubEphemeral, int64, int64) {
		repo, eph := failoverScenario(now)
		primaryID, secondaryID := int64(10), int64(11)
		repo.creditSess[1][0].Adapter = "opencode"
		repo.creditSess[1][0].AgentType = "opencode"
		repo.creditSess[1][0].Model = "gpt-6.1-terra" // StandardRank
		repo.creditSess[1][0].CWD = "/srv/repo"
		repo.choices = map[int64][]domain.InventoryChoice{5: nonZDRRepoChoices(5, "/srv/repo")}
		repo.accounts[1] = []domain.ToolAccount{
			{ID: primaryID, OwnerUserID: 1, Provider: "opencode", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Key: "oc1"},
			{ID: secondaryID, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, Key: "or1", AutoPick: true},
		}
		repo.installations[1] = []domain.Installation{{
			ID:            11,
			MachineID:     5,
			Tool:          "opencode",
			ToolAccountID: &primaryID,
			Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["opencode/muse-ember-1.1-free","` + domain.OpenRouterFreeRouter + `"]}`),
			Accounts: []domain.InstallationAccount{
				{InstallationID: 11, ToolAccountID: primaryID, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
				{InstallationID: 11, ToolAccountID: secondaryID, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
			},
		}}
		return repo, eph, primaryID, secondaryID
	}

	t.Run("switches intra-tool from exhausted primary account to healthy secondary account", func(t *testing.T) {
		repo, eph, primaryID, secondaryID := setupOpencodeMultiAccount()
		full, room := 100.0, 5.0
		repo.quotas[1] = []domain.QuotaWindow{
			{ToolAccountID: primaryID, WindowName: "5h", Utilization: &full, MeasuredAt: now},
			{ToolAccountID: secondaryID, WindowName: "5h", Utilization: &room, MeasuredAt: now},
		}

		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 1 || len(repo.handoffs) != 1 {
			t.Fatalf("actions=%d handoffs=%d, want 1/1", len(repo.actions), len(repo.handoffs))
		}
		var params map[string]any
		if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
			t.Fatalf("unmarshal params: %v", err)
		}
		if params["tool"] != "opencode" || params["model"] != domain.OpenRouterFreeRouter {
			t.Fatalf("picked %v/%v, want opencode/%s", params["tool"], params["model"], domain.OpenRouterFreeRouter)
		}
		if repo.actions[0].TargetToolAccountID == nil || *repo.actions[0].TargetToolAccountID != secondaryID {
			t.Fatalf("TargetToolAccountID = %v, want secondary account %d", repo.actions[0].TargetToolAccountID, secondaryID)
		}
	})

	t.Run("switches intra-tool to secondary account when primary account suffers launch failures", func(t *testing.T) {
		repo, eph, primaryID, secondaryID := setupOpencodeMultiAccount()
		okUtil, room := 10.0, 5.0
		repo.quotas[1] = []domain.QuotaWindow{
			{ToolAccountID: primaryID, WindowName: "5h", Utilization: &okUtil, MeasuredAt: now},
			{ToolAccountID: secondaryID, WindowName: "5h", Utilization: &room, MeasuredAt: now},
		}
		repo.launchOutcomes = map[int64][]domain.ProviderLaunchOutcome{
			1: {
				{Provider: "opencode", Succeeded: false, FinishedAt: now.Add(-15 * time.Minute)},
				{Provider: "opencode", Succeeded: false, FinishedAt: now.Add(-10 * time.Minute)},
				{Provider: "opencode", Succeeded: false, FinishedAt: now.Add(-5 * time.Minute)},
			},
		}

		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 1 || len(repo.handoffs) != 1 {
			t.Fatalf("actions=%d handoffs=%d, want 1/1 (multi-account installation must not be discarded when only primary fails)", len(repo.actions), len(repo.handoffs))
		}
		var params map[string]any
		if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
			t.Fatalf("unmarshal params: %v", err)
		}
		if params["tool"] != "opencode" || params["model"] != domain.OpenRouterFreeRouter {
			t.Fatalf("picked %v/%v, want opencode/%s", params["tool"], params["model"], domain.OpenRouterFreeRouter)
		}
		if repo.actions[0].TargetToolAccountID == nil || *repo.actions[0].TargetToolAccountID != secondaryID {
			t.Fatalf("TargetToolAccountID = %v, want secondary account %d", repo.actions[0].TargetToolAccountID, secondaryID)
		}
	})

	t.Run("single-account tool still blocks intra-tool failover", func(t *testing.T) {
		repo, eph := failoverScenario(now)
		anthID := int64(1)
		repo.installations[1] = []domain.Installation{{
			ID:            10,
			MachineID:     5,
			Tool:          "claude-code",
			ToolAccountID: &anthID,
			Capabilities:  json.RawMessage(`{"state":"confirmed"}`),
		}}

		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 0 || len(repo.handoffs) != 0 {
			t.Fatalf("actions=%d handoffs=%d, want 0/0 for single-account tool", len(repo.actions), len(repo.handoffs))
		}
		if repo.sysMsgs != 2 {
			t.Fatalf("sysMsgs = %d, want 2", repo.sysMsgs)
		}
	})
}
