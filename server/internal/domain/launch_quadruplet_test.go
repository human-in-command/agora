package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestCheckModelRequiresTool(t *testing.T) {
	cases := []struct {
		tool, model string
		wantRefusal bool
	}{
		{"", "", false},
		{"", "auto", false},
		{"", "default", false},
		{"auto", "", false},
		{"auto", "auto", false},
		{"", "claude-sonnet-5-5", true},
		{"auto", "claude-sonnet-5-5", true},
		{"claude-code", "claude-sonnet-5-5", false},
		{"opencode", "localbox/qwen-35b", false},
	}
	for _, tc := range cases {
		ref := CheckModelRequiresTool(tc.tool, tc.model)
		if (ref != nil) != tc.wantRefusal {
			t.Fatalf("CheckModelRequiresTool(%q, %q): refused=%v, want %v", tc.tool, tc.model, ref != nil, tc.wantRefusal)
		}
		if ref != nil && (ref.HTTPStatus() != 422 || ref.Code != apiv3.CodeInvalidField) {
			t.Fatalf("CheckModelRequiresTool(%q, %q): status=%d code=%s", tc.tool, tc.model, ref.HTTPStatus(), ref.Code)
		}
	}
}

func TestMatchInstallationModelRespectsProviderPrefix(t *testing.T) {
	zenID, localID := int64(1), int64(2)
	inst := Installation{
		ID:            10,
		MachineName:   "devbox",
		Tool:          "opencode",
		ToolAccountID: &zenID,
		Accounts: []InstallationAccount{
			{InstallationID: 10, ToolAccountID: zenID, Models: []byte(`["opencode/qwen-35b"]`)},
			{InstallationID: 10, ToolAccountID: localID, Models: []byte(`["localbox/qwen-35b"]`)},
		},
	}

	if got, ok := MatchInstallationModel(inst, "localbox/qwen-35b"); !ok || got != "localbox/qwen-35b" {
		t.Fatalf("MatchInstallationModel(localbox/qwen-35b) = (%q, %v), want exact match", got, ok)
	}
	// A different provider prefix must never silently match another provider's bare name.
	if got, ok := MatchInstallationModel(inst, "otherprov/qwen-35b"); ok {
		t.Fatalf("MatchInstallationModel(otherprov/qwen-35b) = %q, want no match", got)
	}
}

func TestResolveLaunchAccountFromInstallationModelsAndMargin(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	zenID, localID, or1ID, or2ID := int64(10), int64(20), int64(30), int64(31)
	accounts := []ToolAccount{
		{ID: zenID, Provider: "opencode", Label: "OpenCode Zen", Type: AccountTypeSubscription, BillingTier: BillingTierFree},
		{ID: localID, Provider: "localbox", Label: "Local Box", Type: AccountTypeLocal, BillingTier: BillingTierLocal},
		{ID: or1ID, Provider: "openrouter", Label: "OpenRouter A", Type: AccountTypeSubscription, BillingTier: BillingTierFree},
		{ID: or2ID, Provider: "openrouter", Label: "OpenRouter B", Type: AccountTypeSubscription, BillingTier: BillingTierFree},
	}
	inst := Installation{
		ID:            5,
		MachineName:   "devbox",
		Tool:          "opencode",
		ToolAccountID: &zenID, // default account of the installation
		Accounts: []InstallationAccount{
			{InstallationID: 5, ToolAccountID: zenID, Models: []byte(`["opencode/zen-free"]`)},
			{InstallationID: 5, ToolAccountID: localID, Models: []byte(`["localbox/qwen-35b"]`)},
			{InstallationID: 5, ToolAccountID: or1ID, Models: []byte(`["openrouter/openrouter/free"]`)},
			{InstallationID: 5, ToolAccountID: or2ID, Models: []byte(`["openrouter/openrouter/free"]`)},
		},
	}

	// 1. Model on secondary local account resolves to localID, never zenID.
	res := ResolveLaunchAccount(LaunchAccountInput{
		Installation: inst,
		ModelID:      "localbox/qwen-35b",
		Accounts:     accounts,
		Now:          now,
	})
	if res.AccountID == nil || *res.AccountID != localID || res.Provider != "localbox" {
		t.Fatalf("localbox model resolved to (%v, %q), want (%d, localbox)", res.AccountID, res.Provider, localID)
	}

	// 2. Two accounts of the same provider: the one with more remaining margin wins.
	high, low := 82.0, 15.0
	res2 := ResolveLaunchAccount(LaunchAccountInput{
		Installation: inst,
		ModelID:      OpenRouterFreeRouter,
		Accounts:     accounts,
		Quotas: []QuotaWindow{
			{ToolAccountID: or1ID, WindowName: "day", Utilization: &high, MeasuredAt: now},
			{ToolAccountID: or2ID, WindowName: "day", Utilization: &low, MeasuredAt: now},
		},
		Now: now,
	})
	if res2.AccountID == nil || *res2.AccountID != or2ID {
		t.Fatalf("same-provider tie-break resolved to %v, want %d (15%% used vs 82%%)", res2.AccountID, or2ID)
	}

	// 3. Model outside all account lists is refused with the available models list.
	res3 := ResolveLaunchAccount(LaunchAccountInput{
		Installation: inst,
		ModelID:      "unknown/model-x",
		Accounts:     accounts,
		Now:          now,
	})
	if res3.OutOfCatalog == nil || res3.AccountID != nil {
		t.Fatalf("unknown model: got (%v, %v), want OutOfCatalog refusal", res3.AccountID, res3.OutOfCatalog)
	}
	if !strings.Contains(res3.OutOfCatalog.Why, "localbox/qwen-35b") || !strings.Contains(res3.OutOfCatalog.Why, "opencode/zen-free") {
		t.Fatalf("OutOfCatalog refusal missing available models: %q", res3.OutOfCatalog.Why)
	}

	// 4. Model whose only serving account is suspended returns 409 account_suspended, never zenID.
	suspendedAccounts := append([]ToolAccount(nil), accounts...)
	suspendedAccounts[1].Suspended = true
	res4 := ResolveLaunchAccount(LaunchAccountInput{
		Installation: inst,
		ModelID:      "localbox/qwen-35b",
		Accounts:     suspendedAccounts,
		Now:          now,
	})
	if res4.Suspended == nil || res4.Suspended.Code != CodeAccountSuspended || res4.AccountID != nil {
		t.Fatalf("suspended account model: got (%v, %v), want 409 account_suspended", res4.AccountID, res4.Suspended)
	}
}

func TestResolveLaunchAccountRequestyAndKiloNotDefaultZen(t *testing.T) {
	zenID := int64(10)
	reqID := int64(20)
	kiloID := int64(30)
	inst := Installation{
		ID:            1,
		MachineName:   "workstation",
		Tool:          "opencode",
		ToolAccountID: &zenID,
		Capabilities:  json.RawMessage(`{"models":["opencode/zen-free","requesty/coding/gemini-2.5-pro","kilo/z-ai/glm-5.3:free"]}`),
		Accounts: []InstallationAccount{
			{ToolAccountID: zenID, Provider: "opencode", Label: "OpenCode Zen", IsDefault: true, Models: json.RawMessage(`["opencode/zen-free"]`)},
			{ToolAccountID: reqID, Provider: "requesty", Label: "Requesty", Models: json.RawMessage(`["requesty/coding/gemini-2.5-pro"]`)},
			{ToolAccountID: kiloID, Provider: "kilo", Label: "Kilo Gateway", Models: json.RawMessage(`["kilo/z-ai/glm-5.3:free"]`)},
		},
	}
	accounts := []ToolAccount{
		{ID: zenID, Provider: "opencode", Label: "OpenCode Zen"},
		{ID: reqID, Provider: "requesty", Label: "Requesty"},
		{ID: kiloID, Provider: "kilo", Label: "Kilo Gateway"},
	}
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)

	resReq := ResolveLaunchAccount(LaunchAccountInput{
		Installation: inst,
		ModelID:      "requesty/coding/gemini-2.5-pro",
		Accounts:     accounts,
		Now:          now,
	})
	if resReq.AccountID == nil || *resReq.AccountID != reqID || resReq.Provider != "requesty" {
		t.Fatalf("requesty resolution = %+v, want account %d (requesty)", resReq, reqID)
	}

	resKilo := ResolveLaunchAccount(LaunchAccountInput{
		Installation: inst,
		ModelID:      "kilo/z-ai/glm-5.3:free",
		Accounts:     accounts,
		Now:          now,
	})
	if resKilo.AccountID == nil || *resKilo.AccountID != kiloID || resKilo.Provider != "kilo" {
		t.Fatalf("kilo resolution = %+v, want account %d (kilo)", resKilo, kiloID)
	}

	// Partially migrated installation: requesty/ model in capabilities.models
	// with owner requesty account, while installation_accounts only lists Zen.
	partialInst := inst
	partialInst.Accounts = inst.Accounts[:1]
	resPartial := ResolveLaunchAccount(LaunchAccountInput{
		Installation: partialInst,
		ModelID:      "requesty/coding/gemini-2.5-pro",
		Accounts:     accounts,
		Now:          now,
	})
	if resPartial.AccountID == nil || *resPartial.AccountID != reqID || resPartial.Provider != "requesty" {
		t.Fatalf("partial requesty resolution = %+v, want account %d (requesty)", resPartial, reqID)
	}
}

func TestResolveLaunchAccountModelOfferedButNotServedByAnyOwnerAccount(t *testing.T) {
	inst := Installation{
		ID: 3, MachineName: "devbox", Tool: "claude-code",
		Accounts: []InstallationAccount{{InstallationID: 3, ToolAccountID: 1, Models: []byte(`["claude-haiku-5-5"]`)}},
	}
	// The owner holds no account: the model is in the tool's catalog, so the refusal must
	// not say it is missing from it.
	res := ResolveLaunchAccount(LaunchAccountInput{Installation: inst, ModelID: "claude-haiku-5-5"})
	if res.OutOfCatalog == nil {
		t.Fatal("no refusal for a model no owner account serves")
	}
	if strings.Contains(res.OutOfCatalog.Why, "catalog") || !strings.Contains(res.OutOfCatalog.Why, "none of your accounts") {
		t.Fatalf("refusal says %q", res.OutOfCatalog.Why)
	}
	// A model the tool does not offer keeps the catalog refusal.
	res = ResolveLaunchAccount(LaunchAccountInput{Installation: inst, ModelID: "claude-unknown-9"})
	if res.OutOfCatalog == nil || !strings.Contains(res.OutOfCatalog.Why, "catalog") {
		t.Fatalf("unknown model refusal = %+v", res.OutOfCatalog)
	}
}
