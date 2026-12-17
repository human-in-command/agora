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
		if m.Tool == "opencode" && m.Account == "openrouter" && m.ID == "free" && m.Rank == BasicRank && m.UpToRank == StandardRank {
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

	// 2. When local is full, the free subscription without a reading (unmeasured,
	// opted in via auto_pick) takes its turn before the measured one and paid (#970).
	arb.LocalUnavailable["local"] = "local_full"
	c = arb.Choose(models, quotas, StandardRank, nil)
	if c == nil || c.Model.Account != "opencode" {
		t.Fatalf("expected unmeasured free (opencode) before measured free and paid, got %+v", c)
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

func TestProviderScopedLevelChoices(t *testing.T) {
	choices := []LevelModelChoice{
		{Tool: "opencode", Provider: "opencode", LevelRank: AdvancedRank, ModelID: "shared-model"},
		{Tool: "opencode", Provider: "openrouter", LevelRank: BasicRank, ModelID: "shared-model"},
	}
	models := []AvailableModel{
		{Tool: "opencode", Account: "opencode", ID: "shared-model", Rank: StandardRank},
		{Tool: "opencode", Account: "openrouter", ID: "shared-model", Rank: StandardRank},
	}
	got := ApplyLevelChoices(models, choices, nil)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Account != "opencode" || !got[0].ServesRank(AdvancedRank) || got[0].ServesRank(BasicRank) {
		t.Errorf("opencode choice: serves advanced, not basic: %+v", got[0])
	}
	if got[1].Account != "openrouter" || !got[1].ServesRank(BasicRank) || got[1].ServesRank(AdvancedRank) {
		t.Errorf("openrouter choice: serves basic, not advanced: %+v", got[1])
	}
}

func TestEffectiveBillingTierAndOverrideGuardrail(t *testing.T) {
	// EffectiveBillingTier: local is always protected; otherwise override wins over detected.
	cases := []struct {
		name     string
		detected BillingTier
		override BillingTier
		want     BillingTier
	}{
		{"local_no_override", BillingTierLocal, "", BillingTierLocal},
		{"local_override_free_ignored", BillingTierLocal, BillingTierFree, BillingTierLocal},
		{"local_override_paid_ignored", BillingTierLocal, BillingTierPaid, BillingTierLocal},
		{"paid_no_override", BillingTierPaid, "", BillingTierPaid},
		{"paid_override_free", BillingTierPaid, BillingTierFree, BillingTierFree},
		{"free_no_override", BillingTierFree, "", BillingTierFree},
		{"free_override_paid", BillingTierFree, BillingTierPaid, BillingTierPaid},
		{"empty_detected_defaults_paid", "", "", BillingTierPaid},
		{"empty_detected_override_free", "", BillingTierFree, BillingTierFree},
		{"invalid_override_falls_back_to_detected", BillingTierFree, BillingTier("enterprise"), BillingTierFree},
	}
	for _, tc := range cases {
		if got := EffectiveBillingTier(tc.detected, tc.override); got != tc.want {
			t.Errorf("%s: EffectiveBillingTier(%q, %q) = %q, want %q", tc.name, tc.detected, tc.override, got, tc.want)
		}
	}

	// EffectiveAccountBillingTier protects type=="local" even when BillingTier is empty.
	localAcc := ToolAccount{ID: 1, Provider: "local-llm", Type: AccountTypeLocal, BillingTierOverride: BillingTierPaid}
	if got := EffectiveAccountBillingTier(localAcc); got != BillingTierLocal {
		t.Fatalf("EffectiveAccountBillingTier(local) = %q, want local", got)
	}

	// IsValidBillingTierOverride accepts only free and paid.
	if !IsValidBillingTierOverride("free") || !IsValidBillingTierOverride("PAID") {
		t.Fatal("expected free and paid to be valid overrides")
	}
	for _, bad := range []string{"", "local", "auto", "enterprise"} {
		if IsValidBillingTierOverride(bad) {
			t.Errorf("IsValidBillingTierOverride(%q) = true, want false", bad)
		}
	}

	// CheckBillingTierOverride returns 409 for local accounts and 422 for invalid values.
	if ref := CheckBillingTierOverride(BillingTierLocal, AccountTypeLocal, BillingTierFree); ref == nil || ref.HTTPStatus() != 409 || ref.Code != CodeLocalBillingTierProtected {
		t.Fatalf("local override refusal = %+v, want 409 %s", ref, CodeLocalBillingTierProtected)
	}
	if ref := CheckBillingTierOverride(BillingTierPaid, AccountTypeSubscription, BillingTier("local")); ref == nil || ref.HTTPStatus() != 422 {
		t.Fatalf("invalid override refusal = %+v, want 422", ref)
	}
	if ref := CheckBillingTierOverride(BillingTierPaid, AccountTypeSubscription, BillingTierFree); ref != nil {
		t.Fatalf("valid override free refused: %+v", ref)
	}
	if ref := CheckBillingTierOverride(BillingTierFree, AccountTypeSubscription, ""); ref == nil || ref.HTTPStatus() != 422 {
		t.Fatalf("an empty override must be refused with 422, got %+v", ref)
	}
}

func TestBillingTiersOfRespectsOverride(t *testing.T) {
	accounts := []ToolAccount{
		{ID: 1, Provider: "anthropic", Type: AccountTypeSubscription, BillingTier: BillingTierPaid, BillingTierOverride: BillingTierFree},
		{ID: 2, Provider: "opencode", Type: AccountTypeSubscription, BillingTier: BillingTierFree, BillingTierOverride: BillingTierPaid},
		{ID: 3, Provider: "local-llm", Type: AccountTypeLocal, BillingTier: BillingTierLocal, BillingTierOverride: BillingTierPaid},
	}
	tiers := BillingTiersOf(accounts)
	if tiers["anthropic"] != BillingTierFree {
		t.Errorf("anthropic tier = %q, want free (overridden)", tiers["anthropic"])
	}
	if tiers["opencode"] != BillingTierPaid {
		t.Errorf("opencode tier = %q, want paid (overridden)", tiers["opencode"])
	}
	if tiers["local-llm"] != BillingTierLocal {
		t.Errorf("local-llm tier = %q, want local (protected)", tiers["local-llm"])
	}
}

func TestEffectiveAutoPick(t *testing.T) {
	cases := []struct {
		name        string
		choiceState string
		tier        BillingTier
		want        bool
	}{
		{"free_absent_defaults_true", "", BillingTierFree, true},
		{"free_confirmed_true", "confirmed", BillingTierFree, true},
		{"free_excluded_false", "excluded", BillingTierFree, false},
		{"paid_absent_defaults_false", "", BillingTierPaid, false},
		{"paid_confirmed_true", "confirmed", BillingTierPaid, true},
		{"paid_excluded_false", "excluded", BillingTierPaid, false},
		{"local_absent_defaults_false", "", BillingTierLocal, false},
		{"local_confirmed_true", "confirmed", BillingTierLocal, true},
		{"local_excluded_false", "excluded", BillingTierLocal, false},
		{"case_and_whitespace_confirmed", " CONFIRMED ", BillingTierPaid, true},
		{"case_and_whitespace_excluded", " Excluded ", BillingTierFree, false},
	}
	for _, tc := range cases {
		if got := EffectiveAutoPick(tc.choiceState, tc.tier); got != tc.want {
			t.Errorf("%s: EffectiveAutoPick(%q, %q) = %v, want %v", tc.name, tc.choiceState, tc.tier, got, tc.want)
		}
	}
}

func TestAllBillingTiers(t *testing.T) {
	t.Parallel()
	got := AllBillingTiers()
	want := []BillingTier{BillingTierLocal, BillingTierFree, BillingTierPaid}
	if len(got) != len(want) {
		t.Fatalf("AllBillingTiers() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("AllBillingTiers()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseBillingTier(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"local", "free", "paid"} {
		got, ok := ParseBillingTier(raw)
		if !ok || got != BillingTier(raw) {
			t.Errorf("ParseBillingTier(%q) = (%q, %v), want (%q, true)", raw, got, ok, raw)
		}
	}
	// Case and surrounding spaces are normalized away.
	got, ok := ParseBillingTier("  PAID\t")
	if !ok || got != BillingTierPaid {
		t.Errorf(`ParseBillingTier("  PAID\t") = (%q, %v), want (%q, true)`, got, ok, BillingTierPaid)
	}
	for _, raw := range []string{"", "  ", "unknown", "freemium", "local,paid"} {
		if got, ok := ParseBillingTier(raw); ok {
			t.Errorf("ParseBillingTier(%q) = (%q, true), want (\"\", false)", raw, got)
		}
	}
}

func TestNormalizeToolAccountLocalProvider(t *testing.T) {
	// A local account declared with the endpoint's id as provider (the
	// installations declaration) and one declared with "local" (the
	// connector's accounts push) normalize to the same row.
	byEndpoint := NormalizeToolAccount(ToolAccount{Provider: "ep0", Type: AccountTypeLocal, Key: "local:ep0:abc"})
	byConnector := NormalizeToolAccount(ToolAccount{Provider: "local", Type: AccountTypeLocal, Key: "local:ep0:abc"})
	if byEndpoint.Provider != LocalAccountProvider || byConnector.Provider != LocalAccountProvider {
		t.Fatalf("local account providers = %q / %q, want %q", byEndpoint.Provider, byConnector.Provider, LocalAccountProvider)
	}
	if byEndpoint.Provider != byConnector.Provider || byEndpoint.Type != byConnector.Type || byEndpoint.Key != byConnector.Key {
		t.Fatalf("both declarations must normalize to the same account: %+v vs %+v", byEndpoint, byConnector)
	}
	// Case and blanks in the type do not hide a local account.
	if got := NormalizeToolAccount(ToolAccount{Provider: "ep0", Type: " Local "}); got.Provider != LocalAccountProvider {
		t.Fatalf("type %q normalized to provider %q, want %q", " Local ", got.Provider, LocalAccountProvider)
	}
	// Other account types keep their provider untouched.
	sub := NormalizeToolAccount(ToolAccount{Provider: "mistral", Type: AccountTypeSubscription, Key: "sub:1"})
	if sub.Provider != "mistral" {
		t.Fatalf("subscription provider changed to %q", sub.Provider)
	}
	api := NormalizeToolAccount(ToolAccount{Provider: "ep0", Type: AccountTypeAPI, Key: "api:1"})
	if api.Provider != "ep0" {
		t.Fatalf("api account provider changed to %q, want it kept", api.Provider)
	}
}
