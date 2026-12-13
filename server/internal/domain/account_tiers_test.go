package domain

import (
	"strings"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

func TestMultiProviderGridFilenameAndMerge(t *testing.T) {
	// Matching suffix passes.
	if _, err := parseModelFile("opencode__opencode", []byte(`{"provider":"opencode","models":[]}`)); err != nil {
		t.Fatalf("opencode__opencode rejected: %v", err)
	}
	if _, err := parseModelFile("opencode__openrouter", []byte(`{"provider":"openrouter","models":[{"model":"free","level":"standard"}]}`)); err != nil {
		t.Fatalf("opencode__openrouter rejected: %v", err)
	}
	// Mismatched suffix is rejected.
	if _, err := parseModelFile("opencode__opencode", []byte(`{"provider":"openrouter","models":[]}`)); err == nil {
		t.Fatal("mismatched filename suffix accepted")
	}
	if _, err := parseModelFile("opencode__", []byte(`{"provider":"opencode","models":[]}`)); err == nil {
		t.Fatal("empty filename suffix accepted")
	}

	// Instance files merge per (tool, provider) without colliding across providers of the same tool.
	_, problems := instanceModels(t, map[string]string{
		"opencode__opencode.json": `{"provider":"opencode","models":[{"model":"zen-model","level":"standard"}]}`,
	})
	if len(problems) != 0 {
		t.Fatalf("instance problems: %v", problems)
	}
	var gotOpencode, gotOpenrouter bool
	for _, m := range ShippedModels() {
		if m.Tool == "opencode" && m.Account == "opencode" && m.ID == "zen-model" && m.Rank == StandardRank {
			gotOpencode = true
		}
		if m.Tool == "opencode" && m.Account == "openrouter" && m.ID == "free" && m.Rank == StandardRank {
			gotOpenrouter = true
		}
	}
	if !gotOpencode || !gotOpenrouter {
		t.Fatalf("expected both opencode__opencode and opencode__openrouter in merged grid (opencode=%v, openrouter=%v)", gotOpencode, gotOpenrouter)
	}
}

func TestSupportsParallelAccountsAnd409Refusal(t *testing.T) {
	if !SupportsParallelAccounts("opencode") {
		t.Fatal("opencode must support parallel accounts")
	}
	if !SupportsParallelAccounts("open-code") {
		t.Fatal("opencode alias must support parallel accounts")
	}
	for _, tool := range []string{"claude-code", "codex", "gemini", "zcode", "cursor-agent", "vibe", "grok"} {
		if SupportsParallelAccounts(tool) {
			t.Errorf("%s must not support parallel accounts in this phase", tool)
		}
	}

	existing := []ToolAccount{{ID: 1, Provider: "anthropic", Label: "Claude Pro", Key: "anthropic:1"}}
	second := ToolAccount{ID: 2, Provider: "anthropic", Label: "Claude Team", Key: "anthropic:2"}

	// Non-parallel tool refuses a second distinct account with 409 naming the existing account.
	ref := CheckParallelAccountAssignment("claude-code", existing, second)
	if ref == nil {
		t.Fatal("expected 409 refusal for second account on claude-code")
	}
	if ref.HTTPStatus() != 409 || ref.Code != CodeParallelAccountsUnsupported {
		t.Fatalf("refusal = (%d, %s), want (409, %s)", ref.HTTPStatus(), ref.Code, CodeParallelAccountsUnsupported)
	}
	if !strings.Contains(ref.Why, "Claude Pro") || !strings.Contains(ref.WhatToDo, "Claude Pro") {
		t.Fatalf("409 refusal must name the already-attached account: why=%q what_to_do=%q", ref.Why, ref.WhatToDo)
	}

	// Re-attaching the same account is allowed.
	if ref := CheckParallelAccountAssignment("claude-code", existing, existing[0]); ref != nil {
		t.Fatalf("same account refused: %+v", ref)
	}

	// Parallel-capable tool allows a second distinct account.
	if ref := CheckParallelAccountAssignment("opencode", existing, second); ref != nil {
		t.Fatalf("opencode refused second account: %+v", ref)
	}
}

func TestLocalAccountCapacityAndUnknownAvailability(t *testing.T) {
	// Unknown availability (Available == nil) is never eligible.
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{MaxSlots: intPtr(2)}, 0); ok || reason != "unknown_availability" {
		t.Fatalf("nil Available = (%v, %q), want (false, unknown_availability)", ok, reason)
	}
	// Unavailable / offline.
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{Available: boolPtr(false), MaxSlots: intPtr(2)}, 0); ok || reason != "local_unavailable" {
		t.Fatalf("Available=false = (%v, %q), want (false, local_unavailable)", ok, reason)
	}
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{Available: boolPtr(true), Status: "offline", MaxSlots: intPtr(2)}, 0); ok || reason != "local_unavailable" {
		t.Fatalf("Status=offline = (%v, %q), want (false, local_unavailable)", ok, reason)
	}
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{Available: boolPtr(true), Status: "busy", MaxSlots: intPtr(2)}, 0); ok || reason != "local_busy" {
		t.Fatalf("Status=busy = (%v, %q), want (false, local_busy)", ok, reason)
	}
	// Server-side active sessions reach max_slots.
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{Available: boolPtr(true), Status: "ready", MaxSlots: intPtr(2)}, 2); ok || reason != "local_full" {
		t.Fatalf("active==max_slots = (%v, %q), want (false, local_full)", ok, reason)
	}
	// Connector-reported available_slots == 0 overrides even if server count is 0.
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{Available: boolPtr(true), Status: "ready", MaxSlots: intPtr(2), AvailableSlots: intPtr(0)}, 0); ok || reason != "local_full" {
		t.Fatalf("available_slots==0 = (%v, %q), want (false, local_full)", ok, reason)
	}
	// Available with free slots passes.
	if ok, reason := LocalAccountHasCapacity(InstallationAccount{Available: boolPtr(true), Status: "ready", MaxSlots: intPtr(2), AvailableSlots: intPtr(1)}, 1); !ok || reason != "" {
		t.Fatalf("available with free slot = (%v, %q), want (true, \"\")", ok, reason)
	}
}

func TestAutoChoiceOrderLocalThenFreeThenPaidAndNativeFirst(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	localModel := AvailableModel{ID: "local-qwen", Rank: StandardRank, Account: "local", Tool: "opencode"}
	freeNative := AvailableModel{ID: "zen-free", Rank: StandardRank, Account: "opencode", Tool: "opencode"}
	freeRouter := AvailableModel{ID: OpenRouterFreeRouter, Rank: StandardRank, Account: "openrouter", Tool: "opencode"}
	paidModel := AvailableModel{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"}

	models := []AvailableModel{paidModel, freeRouter, freeNative, localModel}
	quotas := map[string]QuotaAccount{
		"openrouter": {Provider: "openrouter", Quotas: map[string]float64{"day": 10}, Now: now},
		"anthropic":  {Provider: "anthropic", Quotas: map[string]float64{"5h": 5}, Now: now},
	}

	arb := NewDefaultArbiter()
	arb.AccountTiers = map[string]BillingTier{
		"local":      BillingTierLocal,
		"opencode":   BillingTierFree,
		"openrouter": BillingTierFree,
		"anthropic":  BillingTierPaid,
	}

	// 1. Local available with slots wins over free and paid.
	c := arb.Choose(models, quotas, StandardRank, nil)
	if c == nil || c.Model.Account != "local" {
		t.Fatalf("expected local first, got %+v", c)
	}

	// 2. When local is full, free (measured) beats free (unmeasured) and paid.
	arb.LocalUnavailable["local"] = "local_full"
	c = arb.Choose(models, quotas, StandardRank, nil)
	if c == nil || c.Model.Account != "openrouter" {
		t.Fatalf("expected measured free (openrouter) before unmeasured free and paid, got %+v", c)
	}

	// 3. When both free providers are measured, native provider (opencode) beats non-native (openrouter).
	quotasBothMeasured := map[string]QuotaAccount{
		"opencode":   {Provider: "opencode", Quotas: map[string]float64{"day": 50}, Now: now},
		"openrouter": {Provider: "openrouter", Quotas: map[string]float64{"day": 10}, Now: now},
		"anthropic":  {Provider: "anthropic", Quotas: map[string]float64{"5h": 5}, Now: now},
	}
	c = arb.Choose(models, quotasBothMeasured, StandardRank, nil)
	if c == nil || c.Model.Account != "opencode" {
		t.Fatalf("expected native free provider (opencode) before openrouter, got %+v", c)
	}

	// 4. Unmeasured free with auto_pick (not in Unknown) still beats paid when measured free is paused/saturated.
	arb.QuotaPaused["openrouter"] = true
	c = arb.Choose(models, quotas, StandardRank, nil)
	if c == nil || c.Model.Account != "opencode" {
		t.Fatalf("expected unmeasured free with auto_pick before paid, got %+v", c)
	}

	// 5. Unmeasured free WITHOUT auto_pick is in Unknown -> falls through to paid (anthropic).
	arb.Unknown["opencode"] = true
	c = arb.Choose(models, quotas, StandardRank, nil)
	if c == nil || c.Model.Account != "anthropic" {
		t.Fatalf("expected paid (anthropic) when local full and free unavailable, got %+v", c)
	}
}

func TestUnknownFillingsRespectsLocalAndFreeAutoPick(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	accounts := []ToolAccount{
		{ID: 1, Provider: "local", Type: AccountTypeLocal, BillingTier: BillingTierLocal},
		{ID: 2, Provider: "opencode", Type: AccountTypeSubscription, BillingTier: BillingTierFree, AutoPick: true},
		{ID: 3, Provider: "mistral", Type: AccountTypeSubscription, BillingTier: BillingTierFree, AutoPick: false},
		{ID: 4, Provider: "anthropic", Type: AccountTypeSubscription, BillingTier: BillingTierPaid},
	}
	unknown := UnknownFillings(accounts, nil, now)
	if unknown["local"] {
		t.Fatal("local account must not be marked unknown_filling")
	}
	if unknown["opencode"] {
		t.Fatal("free account with auto_pick must not be marked unknown_filling")
	}
	if !unknown["mistral"] {
		t.Fatal("unmeasured free account without auto_pick must be marked unknown_filling")
	}
	if unknown["anthropic"] {
		t.Fatal("read provider anthropic must not be marked unknown_filling")
	}
}

func TestProviderScopedUserLevelOverrides(t *testing.T) {
	overrides := []UserLevelOverride{
		{Tool: "opencode", Provider: "opencode", ModelID: "shared-model", Rank: AdvancedRank},
		{Tool: "opencode", Provider: "openrouter", ModelID: "shared-model", Rank: BasicRank},
	}
	models := []AvailableModel{
		{Tool: "opencode", Account: "opencode", ID: "shared-model", Rank: StandardRank},
		{Tool: "opencode", Account: "openrouter", ID: "shared-model", Rank: StandardRank},
	}
	got := ApplyUserLevelOverrides(models, overrides, false)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Account != "opencode" || got[0].Rank != AdvancedRank {
		t.Errorf("opencode override = %+v, want rank %d", got[0], AdvancedRank)
	}
	if got[1].Account != "openrouter" || got[1].Rank != BasicRank {
		t.Errorf("openrouter override = %+v, want rank %d", got[1], BasicRank)
	}
}
