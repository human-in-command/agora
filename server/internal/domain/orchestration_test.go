package domain

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestParseLevelAndReservedHumanOnlyPermission(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"fast", FastRank},
		{"10", FastRank},
		{"standard", StandardRank},
		{"20", StandardRank},
		{"advanced", AdvancedRank},
		{"30", AdvancedRank},
		{"expert", ExpertRank},
		{"40", ExpertRank},
		{"max", MaxRank},
		{"50", MaxRank},
		{"", 0},
	}
	for _, tc := range cases {
		got, ref := ParseLevel(tc.raw)
		if ref != nil {
			t.Fatalf("ParseLevel(%q) unexpected refusal: %v", tc.raw, ref)
		}
		if got != tc.want {
			t.Fatalf("ParseLevel(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}

	// Pre-1.0 clean rename (ADR 0001): legacy aliases must be rejected with 422.
	for _, legacy := range []string{"petite-main", "small-hands", "helper", "agent", "coordinateur", "coordinator", "no-one-else", "invalid-tier"} {
		if _, ref := ParseLevel(legacy); ref == nil || ref.Status != 422 {
			t.Fatalf("expected 422 refusal for legacy/unknown level %q, got %v", legacy, ref)
		}
	}

	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	agentActor := Actor{Kind: ActorSession, SessionID: 10, AgentID: 2}
	if ref := CheckLevelPermission(agentActor, MaxRank, nil, now); ref == nil || ref.Status != 409 || ref.Code != CodeHumanApprovalRequired {
		t.Fatalf("agent requesting max level without approval must get 409 %s, got %v", CodeHumanApprovalRequired, ref)
	}

	if ref := CheckLevelPermission(agentActor, ExpertRank, nil, now); ref != nil {
		t.Fatalf("agent should be allowed expert level, got %v", ref)
	}

	humanActor := Actor{Kind: ActorOperator, UserID: 1, PlatformAdmin: true}
	if ref := CheckLevelPermission(humanActor, MaxRank, nil, now); ref != nil {
		t.Fatalf("human operator should be allowed max level, got %v", ref)
	}
}

func TestScopesForModelAndPerScopePressure(t *testing.T) {
	if got := ScopesForModel("gemini", "gemini-4-neon", "google"); len(got) != 2 || got[1] != "gemini" {
		t.Fatalf("google gemini scopes = %v, want ['', 'gemini']", got)
	}
	if got := ScopesForModel("gemini", "claude-opus-5-5", "google"); len(got) != 2 || got[1] != "claude-gpt" {
		t.Fatalf("google claude scopes = %v, want ['', 'claude-gpt']", got)
	}
	if got := ScopesForModel("claude-code", "claude-fable-5-2", "anthropic"); len(got) != 2 || got[1] != "fable" {
		t.Fatalf("anthropic fable scopes = %v, want ['', 'fable']", got)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	google := QuotaAccount{
		Provider: "google",
		Now:      now,
		Scopes: map[string]QuotaAccount{
			"gemini": {
				Provider: "google",
				Quotas:   map[string]float64{"5h": 20},
				Now:      now,
			},
			"claude-gpt": {
				Provider: "google",
				Quotas:   map[string]float64{"5h": 100},
				Now:      now,
			},
		},
	}

	if google.IsSaturatedFor([]string{"", "gemini"}) {
		t.Fatalf("gemini scope should not be saturated")
	}
	if !google.IsSaturatedFor([]string{"", "claude-gpt"}) {
		t.Fatalf("claude-gpt scope should be saturated")
	}
	if p := google.PressureFor([]string{"", "gemini"}); p != 20 {
		t.Fatalf("gemini pressure = %v, want 20", p)
	}
	if p := google.PressureFor([]string{"", "claude-gpt"}); p != 100 {
		t.Fatalf("claude-gpt pressure = %v, want 100", p)
	}
}

func TestPressureCalculationAndWeeklyBrake(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	midWeekReset := now.Add(3*24*time.Hour + 12*time.Hour) // 50% elapsed

	// 5h=30%, week=45% (behind 50% linear pace -> 0 ahead penalty).
	accBehind := QuotaAccount{
		Provider: "google",
		Quotas:   map[string]float64{"5h": 30, "semaine": 45},
		Resets:   map[string]*time.Time{"semaine": &midWeekReset},
		Now:      now,
	}
	if got := accBehind.Pressure(); math.Abs(got-30.0) > 1e-6 {
		t.Fatalf("behind-pace pressure = %v, want 30", got)
	}

	// 5h=20%, week=80% -> weekly brake = 70 + (80-70)*1.5 = 85.
	accBrake := QuotaAccount{
		Provider: "google",
		Quotas:   map[string]float64{"5h": 20, "semaine": 80},
		Resets:   map[string]*time.Time{"semaine": &midWeekReset},
		Now:      now,
	}
	if got := accBrake.Pressure(); math.Abs(got-85.0) > 1e-6 {
		t.Fatalf("weekly brake pressure = %v, want 85", got)
	}

	// Anthropic caution factor (1.3) and 30pt cap on in-flight load.
	anth := QuotaAccount{
		Provider:       "anthropic",
		Quotas:         map[string]float64{"semaine": 50}, // week-only = 50 * 0.85 = 42.5
		ActiveSessions: 2,                                 // 1.3 * (2*6 + 1*2) = 18.2
		IdleSessions:   1,
		Now:            now,
	}
	if got := anth.Pressure(); math.Abs(got-(42.5+18.2)) > 1e-6 {
		t.Fatalf("anthropic pressure = %v, want %v", got, 42.5+18.2)
	}

	anthCapped := QuotaAccount{
		Provider:       "anthropic",
		ActiveSessions: 10,
		IdleSessions:   10,
		Now:            now,
	}
	if got := anthCapped.InFlightLoad(); got != InFlightLoadMaxPts {
		t.Fatalf("capped in-flight load = %v, want %v", got, InFlightLoadMaxPts)
	}
}

func TestArbiterReservedLevelNeverFallbackAndNotchOrdering(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	arb := NewDefaultArbiter()

	models := []AvailableModel{
		{ID: "claude-opus-5-5", Rank: AdvancedRank, Account: "anthropic", Tool: "claude-code"},
		{ID: "gemini-4-neon-high", Rank: AdvancedRank, Account: "google", Tool: "gemini"},
		{ID: "glm-5.3-high", Rank: 29, Account: "zai", Tool: "zcode"},
		{ID: "claude-fable-5-2", Rank: MaxRank, Account: "anthropic", Tool: "claude-code"},
		{ID: "gemini-4-neon-xhigh", Rank: ExpertRank, Account: "google", Tool: "gemini"},
	}

	accounts := map[string]QuotaAccount{
		"anthropic": {Provider: "anthropic", Quotas: map[string]float64{"5h": 50}, Now: now},
		"google":    {Provider: "google", Quotas: map[string]float64{"5h": 40}, Now: now},
		"zai":       {Provider: "zai", Quotas: map[string]float64{"5h": 5}, Now: now},
	}

	// Exact rank 30 member (google, pressure 40) beats notch rank 29 (zai, pressure 5).
	choice := arb.Choose(models, accounts, AdvancedRank, nil, nil)
	if choice == nil || choice.Model.ID != "gemini-4-neon-high" {
		t.Fatalf("expected gemini-4-neon-high, got %+v", choice)
	}

	// Max level never falls back.
	if fb := arb.Fallback(models, accounts, MaxRank, nil, nil); fb != nil {
		t.Fatalf("max level must never fall back, got %+v", fb)
	}

	// Expert level (40) saturated -> falls back to Advanced (30), NEVER to Max (50).
	accounts["google"] = QuotaAccount{Provider: "google", Quotas: map[string]float64{"5h": 100}, Now: now}
	fb := arb.Fallback(models, accounts, ExpertRank, nil, nil)
	if fb == nil {
		t.Fatalf("expected fallback for expert level")
	}
	if fb.Model.Rank == MaxRank {
		t.Fatalf("max level must never be used as fallback, got %+v", fb)
	}
	// Verify BuiltinModelCatalog recalibration invariants:
	// no glm-5.3-high notch at rank 29, hydrogen-xhigh at StandardRank, hydrogen-medium at FastRank.
	for _, m := range BuiltinModelCatalog {
		if strings.EqualFold(m.ID, "glm-5.3-high") {
			t.Fatalf("glm-5.3-high must be removed from BuiltinModelCatalog")
		}
		if strings.EqualFold(m.ID, "glm-5.3") && m.Rank != FastRank {
			t.Fatalf("glm-5.3 rank = %d, want FastRank (%d)", m.Rank, FastRank)
		}
		if strings.EqualFold(m.ID, "gemini-4-hydrogen-xhigh") && m.Rank != StandardRank {
			t.Fatalf("gemini-4-hydrogen-xhigh rank = %d, want StandardRank (%d)", m.Rank, StandardRank)
		}
		if strings.EqualFold(m.ID, "gemini-4-hydrogen-medium") && m.Rank != FastRank {
			t.Fatalf("gemini-4-hydrogen-medium rank = %d, want FastRank (%d)", m.Rank, FastRank)
		}
	}
}

func TestApplyUserLevelOverridesAndEvaluateCandidates(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	arb := NewDefaultArbiter()
	arb.ManualOnly["zai"] = true

	overrides := []UserLevelOverride{
		// Disable claude-sonnet-5-5 on claude-code (rank 0).
		{Tool: "claude-code", ModelID: "claude-sonnet-5-5", Rank: 0},
		// Promote gemini-4-hydrogen-medium from fast (10) to standard (20).
		{Tool: "gemini", ModelID: "gemini-4-hydrogen-medium", Rank: StandardRank},
	}

	effective := ApplyUserLevelOverrides(BuiltinModelCatalog, overrides, true)
	for _, m := range effective {
		if m.Tool == "claude-code" && m.ID == "claude-sonnet-5-5" {
			t.Fatalf("disabled model claude-sonnet-5-5 should be excluded from effective models")
		}
		if m.Tool == "gemini" && m.ID == "gemini-4-hydrogen-medium" && m.Rank != StandardRank {
			t.Fatalf("overridden gemini-4-hydrogen-medium rank = %d, want %d", m.Rank, StandardRank)
		}
	}

	accounts := map[string]QuotaAccount{
		"anthropic": {Provider: "anthropic", Quotas: map[string]float64{"5h": 10}, Now: now},
		"google":    {Provider: "google", Quotas: map[string]float64{"5h": 25}, Now: now},
		"openai":    {Provider: "openai", Quotas: map[string]float64{"5h": 5}, Now: now},
		"zai":       {Provider: "zai", Quotas: map[string]float64{"5h": 5}, Now: now},
	}

	choice := arb.Choose(effective, accounts, StandardRank, nil, nil)
	if choice == nil || choice.Model.Tool != "gemini" {
		t.Fatalf("expected gemini winner at standard rank after disabling claude-sonnet-5-5, got %+v", choice)
	}

	cands := arb.EvaluateLevelCandidates(BuiltinModelCatalog, overrides, accounts, StandardRank, choice, false, nil)
	reasons := map[string]string{}
	selectedCount := 0
	for _, c := range cands {
		reasons[c.Tool+"/"+c.ModelID] = c.Reason
		if c.Selected {
			selectedCount++
		}
	}
	if selectedCount != 1 {
		t.Fatalf("selectedCount = %d, want 1", selectedCount)
	}
	if reasons["claude-code/claude-sonnet-5-5"] != "disabled" {
		t.Fatalf("claude-sonnet-5-5 reason = %q, want disabled", reasons["claude-code/claude-sonnet-5-5"])
	}
	if reasons["codex/gpt-6.1-terra"] != "backup_provider" {
		t.Fatalf("codex/gpt-6.1-terra reason = %q, want backup_provider", reasons["codex/gpt-6.1-terra"])
	}
	if _, ok := reasons["gemini/gemini-4-hydrogen-medium"]; !ok {
		t.Fatalf("promoted gemini-4-hydrogen-medium missing from standard candidates: %+v", reasons)
	}

	// Fast rank: zai is manual_only.
	fastChoice := arb.Choose(effective, accounts, FastRank, nil, nil)
	fastCands := arb.EvaluateLevelCandidates(BuiltinModelCatalog, overrides, accounts, FastRank, fastChoice, false, nil)
	foundManual := false
	for _, c := range fastCands {
		if c.Tool == "zcode" && c.ModelID == "glm-5.3" && c.Reason == "manual_only" {
			foundManual = true
		}
	}
	if !foundManual {
		t.Fatalf("expected zcode/glm-5.3 to report manual_only in fast candidates: %+v", fastCands)
	}
}

func TestResolveSessionLevel(t *testing.T) {
	// Built-in catalog resolution (with and without explicit effort).
	if got := ResolveSessionLevel("claude-code", "claude-opus-5-5", "medium", nil); got != "advanced" {
		t.Fatalf("claude-opus-5-5 + medium = %q, want advanced", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-sonnet-5-5", "medium", nil); got != "standard" {
		t.Fatalf("claude-sonnet-5-5 + medium = %q, want standard", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-haiku-5-5", "", nil); got != "fast" {
		t.Fatalf("claude-haiku-5-5 = %q, want fast", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-fable-5-2", "max", nil); got != "max" {
		t.Fatalf("claude-fable-5-2 + max = %q, want max", got)
	}
	// Effort-qualified Gemini models distinguish tiers.
	if got := ResolveSessionLevel("gemini", "gemini-4-neon", "medium", nil); got != "standard" {
		t.Fatalf("gemini-4-neon + medium = %q, want standard", got)
	}
	if got := ResolveSessionLevel("gemini", "gemini-4-neon", "high", nil); got != "advanced" {
		t.Fatalf("gemini-4-neon + high = %q, want advanced", got)
	}
	if got := ResolveSessionLevel("gemini", "gemini-4-neon", "xhigh", nil); got != "expert" {
		t.Fatalf("gemini-4-neon + xhigh = %q, want expert", got)
	}
	if got := ResolveSessionLevel("gemini-cli", "gemini-4-neon-xhigh", "xhigh", nil); got != "expert" {
		t.Fatalf("gemini-4-neon-xhigh = %q, want expert", got)
	}
	// User overrides take precedence, including rank 0 (disabled).
	overrides := []UserLevelOverride{
		{Tool: "claude-code", ModelID: "claude-opus-5-5", Rank: ExpertRank},
		{Tool: "claude-code", ModelID: "claude-haiku-5-5", Rank: 0},
	}
	if got := ResolveSessionLevel("claude-code", "claude-opus-5-5", "medium", overrides); got != "expert" {
		t.Fatalf("overridden claude-opus-5-5 = %q, want expert", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-haiku-5-5", "", overrides); got != "" {
		t.Fatalf("disabled claude-haiku-5-5 = %q, want empty", got)
	}
	// Unknown or empty models return empty string.
	if got := ResolveSessionLevel("claude-code", "unknown-model-9", "high", nil); got != "" {
		t.Fatalf("unknown model = %q, want empty", got)
	}
	if got := ResolveSessionLevel("claude-code", "", "high", nil); got != "" {
		t.Fatalf("empty model = %q, want empty", got)
	}
}

func TestDynamicPreventiveThreshold5h(t *testing.T) {
	if got := PreventiveThreshold5h("google", 1, 0, 90, 68); got != 90 {
		t.Fatalf("solo threshold = %v, want 90", got)
	}
	// Anthropic: 3 active (2 extra) + 2 idle -> 90 - 1.3*(8 + 3) = 75.7
	if got := PreventiveThreshold5h("anthropic", 3, 2, 90, 68); math.Abs(got-75.7) > 1e-6 {
		t.Fatalf("anthropic fleet threshold = %v, want 75.7", got)
	}
	// Floor at 68%
	if got := PreventiveThreshold5h("anthropic", 10, 5, 90, 68); got != 68 {
		t.Fatalf("floor threshold = %v, want 68", got)
	}
}

func TestSessionIsWarmAndEligibleForFailover(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	twoMinAgo := now.Add(-2 * time.Minute)
	tenMinAgo := now.Add(-10 * time.Minute)
	hourAgo := now.Add(-1 * time.Hour)

	if !SessionIsWarm(false, "", &hourAgo, &twoMinAgo, nil, now, WarmHandoffWindow) {
		t.Fatalf("session that spoke 2 min ago must be warm")
	}
	if SessionIsWarm(false, "idle", &hourAgo, &tenMinAgo, nil, now, WarmHandoffWindow) {
		t.Fatalf("dormant session (10 min ago) must not be warm")
	}

	// Preventive mode: dormant session must NOT fail over.
	if SessionEligibleForFailover(CreditStatePreventive, false, "idle", &hourAgo, &tenMinAgo, nil, now, false, false, WarmHandoffWindow, WallPendingWindow) {
		t.Fatalf("dormant session must not be eligible in preventive mode")
	}

	// Wall mode: live 429 makes dormant session eligible.
	if !SessionEligibleForFailover(CreditStateWall, false, "idle", &hourAgo, &hourAgo, nil, now, true, false, WarmHandoffWindow, WallPendingWindow) {
		t.Fatalf("live 429 must make session eligible in wall mode")
	}

	// Wall mode: unanswered incoming message within 15 min makes session eligible.
	if !SessionEligibleForFailover(CreditStateWall, false, "idle", &hourAgo, &hourAgo, &tenMinAgo, now, false, false, WarmHandoffWindow, WallPendingWindow) {
		t.Fatalf("unanswered recent incoming message must make session eligible in wall mode")
	}

	// Default auto_switch_on_quota must be off.
	if DefaultAutoSwitchOnQuota {
		t.Fatalf("DefaultAutoSwitchOnQuota must be false by default")
	}
}

func TestEvaluateCompatStatus(t *testing.T) {
	if got := EvaluateCompatStatus("1.5.0", "1.0.0", "2.0.0"); got != CompatStatusSupported {
		t.Fatalf("got %s, want %s", got, CompatStatusSupported)
	}
	if got := EvaluateCompatStatus("0.9.0", "1.0.0", "2.0.0"); got != CompatStatusUnsupportedOlder {
		t.Fatalf("got %s, want %s", got, CompatStatusUnsupportedOlder)
	}
	if got := EvaluateCompatStatus("2.1.0", "1.0.0", "2.0.0"); got != CompatStatusUntestedNewer {
		t.Fatalf("got %s, want %s", got, CompatStatusUntestedNewer)
	}
	if got := EvaluateCompatStatus("not-semver", "1.0.0", "2.0.0"); got != CompatStatusUnknown {
		t.Fatalf("got %s, want %s", got, CompatStatusUnknown)
	}
}
