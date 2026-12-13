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
		{"basic", BasicRank},
		{"10", BasicRank},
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

func TestScopesForModelAndPerScopeFilling(t *testing.T) {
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
	if f, known := google.FillingFor([]string{"", "gemini"}); !known || f != 20 {
		t.Fatalf("gemini filling = %v (%v), want 20", f, known)
	}
	if f, known := google.FillingFor([]string{"", "claude-gpt"}); !known || f != 100 {
		t.Fatalf("claude-gpt filling = %v (%v), want 100", f, known)
	}
}

func TestScopedAccountWithoutApplicableScopeDoesNotFallBackToAllScopes(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	scoped := QuotaAccount{
		Provider: "google",
		Now:      now,
		Scopes: map[string]QuotaAccount{
			"scope-a": {
				Provider: "google",
				Quotas:   map[string]float64{"week": 100},
				Resets:   map[string]*time.Time{"week": &reset},
				Now:      now,
			},
			"scope-b": {
				Provider: "google",
				Quotas:   map[string]float64{"week": 6},
				Resets:   map[string]*time.Time{"week": &reset},
				Now:      now,
			},
		},
	}

	// No scope applies (and no default "" scope): must not fall back to all scopes.
	for _, applicable := range [][]string{{"", "scope-c"}, {"scope-c"}, nil} {
		if scoped.IsSaturatedFor(applicable) {
			t.Fatalf("IsSaturatedFor(%v) = true, want false when no scope applies", applicable)
		}
		if f, known := scoped.FillingFor(applicable); known || f != 0 {
			t.Fatalf("FillingFor(%v) = (%v, %v), want (0, false)", applicable, f, known)
		}
		if p, known := scoped.PaceFor(applicable); known || p != 0 {
			t.Fatalf("PaceFor(%v) = (%v, %v), want (0, false)", applicable, p, known)
		}
	}

	// With a default "" scope, an unmatched named scope still falls back to "".
	withDefault := QuotaAccount{
		Provider: "anthropic",
		Now:      now,
		Scopes: map[string]QuotaAccount{
			"": {
				Provider: "anthropic",
				Quotas:   map[string]float64{"5h": 35},
				Now:      now,
			},
			"fable": {
				Provider: "anthropic",
				Quotas:   map[string]float64{"5h": 100},
				Now:      now,
			},
		},
	}
	if withDefault.IsSaturatedFor([]string{"sonnet"}) {
		t.Fatalf("expected default '' scope (35%%) not to be saturated")
	}
	if f, known := withDefault.FillingFor([]string{"sonnet"}); !known || f != 35 {
		t.Fatalf("FillingFor(['sonnet']) with default scope = (%v, %v), want (35, true)", f, known)
	}

	// Unscoped account (len(Scopes) == 0): global Quotas still apply unchanged.
	unscoped := QuotaAccount{
		Provider: "zai",
		Quotas:   map[string]float64{"5h": 100},
		Resets:   map[string]*time.Time{"5h": &reset},
		Now:      now,
	}
	if !unscoped.IsSaturatedFor([]string{"", "anything"}) {
		t.Fatalf("unscoped saturated account must report IsSaturatedFor=true")
	}
	if f, known := unscoped.FillingFor([]string{"", "anything"}); !known || f != 100 {
		t.Fatalf("unscoped FillingFor = (%v, %v), want (100, true)", f, known)
	}
	if _, known := unscoped.PaceFor([]string{"", "anything"}); !known {
		t.Fatalf("unscoped PaceFor should be known")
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

	// Exact rank 30 member (google, 40% full) beats notch rank 29 (zai, 5% full).
	choice := arb.Choose(models, accounts, AdvancedRank, nil)
	if choice == nil || choice.Model.ID != "gemini-4-neon-high" {
		t.Fatalf("expected gemini-4-neon-high, got %+v", choice)
	}

	// Max level never falls back.
	if fb := arb.Fallback(models, accounts, MaxRank, nil); fb != nil {
		t.Fatalf("max level must never fall back, got %+v", fb)
	}

	// Expert level (40) saturated -> falls back to Advanced (30), NEVER to Max (50).
	accounts["google"] = QuotaAccount{Provider: "google", Quotas: map[string]float64{"5h": 100}, Now: now}
	fb := arb.Fallback(models, accounts, ExpertRank, nil)
	if fb == nil {
		t.Fatalf("expected fallback for expert level")
	}
	if fb.Model.Rank == MaxRank {
		t.Fatalf("max level must never be used as fallback, got %+v", fb)
	}
	// Verify grid recalibration invariants:
	// no glm-5.3-high notch, hydrogen-xhigh at AdvancedRank, hydrogen-medium at StandardRank, hydrogen-low at BasicRank.
	for _, m := range ShippedModels() {
		if strings.EqualFold(m.ID, "glm-5.3-high") {
			t.Fatalf("glm-5.3-high must stay out of the grid")
		}
		if strings.EqualFold(m.ID, "glm-5.3") && m.Rank != StandardRank {
			t.Fatalf("glm-5.3 rank = %d, want StandardRank (%d)", m.Rank, StandardRank)
		}
		if strings.EqualFold(m.ID, "glm-5.3-flash") && m.Rank != BasicRank {
			t.Fatalf("glm-5.3-flash rank = %d, want BasicRank (%d)", m.Rank, BasicRank)
		}
		if strings.EqualFold(m.ID, "gemini-4-hydrogen-xhigh") && m.Rank != AdvancedRank {
			t.Fatalf("gemini-4-hydrogen-xhigh rank = %d, want AdvancedRank (%d)", m.Rank, AdvancedRank)
		}
		if strings.EqualFold(m.ID, "gemini-4-hydrogen-medium") && m.Rank != StandardRank {
			t.Fatalf("gemini-4-hydrogen-medium rank = %d, want StandardRank (%d)", m.Rank, StandardRank)
		}
		if strings.EqualFold(m.ID, "gemini-4-hydrogen-low") && m.Rank != BasicRank {
			t.Fatalf("gemini-4-hydrogen-low rank = %d, want BasicRank (%d)", m.Rank, BasicRank)
		}
	}
}

func TestApplyUserLevelOverridesAndEvaluateCandidates(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	arb := NewDefaultArbiter()
	arb.ManualOnly["zai"] = true
	arb.Unknown = map[string]bool{"openai": true}

	overrides := []UserLevelOverride{
		// Disable claude-haiku-5-5-high on claude-code (rank 0).
		{Tool: "claude-code", ModelID: "claude-haiku-5-5-high", Rank: 0},
		// Promote gemini-4-hydrogen-low from basic (10) to standard (20).
		{Tool: "gemini", ModelID: "gemini-4-hydrogen-low", Rank: StandardRank},
	}

	effective := ApplyUserLevelOverrides(ShippedModels(), overrides, true)
	for _, m := range effective {
		if m.Tool == "claude-code" && m.LevelID() == "claude-haiku-5-5-high" {
			t.Fatalf("disabled model claude-haiku-5-5-high should be excluded from effective models")
		}
		if m.Tool == "gemini" && m.ID == "gemini-4-hydrogen-low" && m.Rank != StandardRank {
			t.Fatalf("overridden gemini-4-hydrogen-low rank = %d, want %d", m.Rank, StandardRank)
		}
	}

	accounts := map[string]QuotaAccount{
		"anthropic": {Provider: "anthropic", Quotas: map[string]float64{"5h": 10}, Now: now},
		"google":    {Provider: "google", Quotas: map[string]float64{"5h": 25}, Now: now},
		"openai":    {Provider: "openai", Quotas: map[string]float64{"5h": 5}, Now: now},
		"zai":       {Provider: "zai", Quotas: map[string]float64{"5h": 5}, Now: now},
	}

	choice := arb.Choose(effective, accounts, StandardRank, nil)
	if choice == nil || choice.Model.Tool != "gemini" {
		t.Fatalf("expected gemini winner at standard rank after disabling claude-haiku-5-5-high, got %+v", choice)
	}

	cands := arb.EvaluateLevelCandidates(ShippedModels(), overrides, accounts, StandardRank, choice, false, nil)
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
	if reasons["claude-code/claude-haiku-5-5-high"] != "disabled" {
		t.Fatalf("claude-haiku-5-5-high reason = %q, want disabled", reasons["claude-code/claude-haiku-5-5-high"])
	}
	if reasons["codex/gpt-6.1-terra"] != "unknown_filling" {
		t.Fatalf("codex/gpt-6.1-terra reason = %q, want unknown_filling", reasons["codex/gpt-6.1-terra"])
	}
	if _, ok := reasons["gemini/gemini-4-hydrogen-low"]; !ok {
		t.Fatalf("promoted gemini-4-hydrogen-low missing from standard candidates: %+v", reasons)
	}

	// Basic rank: zai is manual_only.
	basicChoice := arb.Choose(effective, accounts, BasicRank, nil)
	basicCands := arb.EvaluateLevelCandidates(ShippedModels(), overrides, accounts, BasicRank, basicChoice, false, nil)
	foundManual := false
	for _, c := range basicCands {
		if c.Tool == "zcode" && c.ModelID == "glm-5.3-flash" && c.Reason == "manual_only" {
			foundManual = true
		}
	}
	if !foundManual {
		t.Fatalf("expected zcode/glm-5.3-flash to report manual_only in basic candidates: %+v", basicCands)
	}
}

func TestResolveSessionLevel(t *testing.T) {
	// Built-in catalog resolution (with and without explicit effort).
	if got := ResolveSessionLevel("claude-code", "claude-opus-5-5", "medium", nil); got != "advanced" {
		t.Fatalf("claude-opus-5-5 + medium = %q, want advanced", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-sonnet-5-5", "medium", nil); got != "advanced" {
		t.Fatalf("claude-sonnet-5-5 + medium = %q, want advanced", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-haiku-5-5", "", nil); got != "basic" {
		t.Fatalf("claude-haiku-5-5 = %q, want basic", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-haiku-5-5", "high", nil); got != "standard" {
		t.Fatalf("claude-haiku-5-5 + high = %q, want standard", got)
	}
	if got := ResolveSessionLevel("claude-code", "claude-fable-5-2", "max", nil); got != "max" {
		t.Fatalf("claude-fable-5-2 + max = %q, want max", got)
	}
	// Effort-qualified Gemini models distinguish tiers.
	if got := ResolveSessionLevel("gemini", "gemini-4-neon", "medium", nil); got != "advanced" {
		t.Fatalf("gemini-4-neon + medium = %q, want advanced", got)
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

func TestAutoSwitchOnUnavailableIsOffByDefault(t *testing.T) {
	// Default auto_switch_on_unavailable must be off.
	if DefaultAutoSwitchOnUnavailable {
		t.Fatalf("DefaultAutoSwitchOnUnavailable must be false by default")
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

func TestUpToRangeArbitrationAndOverrides(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	// ServesRank invariants.
	ranged := AvailableModel{ID: "model-range", Rank: BasicRank, UpToRank: AdvancedRank, Account: "anthropic", Tool: "claude-code"}
	for _, rank := range []int{BasicRank, StandardRank, AdvancedRank} {
		if !ranged.ServesRank(rank) {
			t.Errorf("ServesRank(%d) = false, want true", rank)
		}
	}
	for _, rank := range []int{0, ExpertRank, MaxRank} {
		if ranged.ServesRank(rank) {
			t.Errorf("ServesRank(%d) = true, want false", rank)
		}
	}
	// Defensive: even if UpToRank were set to MaxRank directly, MaxRank is never served via up_to.
	badMax := AvailableModel{ID: "bad-max", Rank: BasicRank, UpToRank: MaxRank, Account: "anthropic", Tool: "claude-code"}
	if badMax.ServesRank(MaxRank) || badMax.ServesRank(StandardRank) {
		t.Errorf("invalid UpToRank=MaxRank must not serve higher tiers")
	}
	// Sub-level notch still serves its level.
	notch := AvailableModel{ID: "notch", Rank: StandardRank - SubLevelNotch, Account: "anthropic", Tool: "claude-code"}
	if !notch.ServesRank(StandardRank) {
		t.Errorf("notch must serve StandardRank")
	}

	// compareCandidates treats rank distance as 0 whenever ServesRank(rank), so JSON order wins.
	singleStd := AvailableModel{ID: "model-std", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"}
	expertOnly := AvailableModel{ID: "model-exp", Rank: ExpertRank, Account: "google", Tool: "gemini"}
	catalog := []AvailableModel{ranged, singleStd, expertOnly}
	accounts := map[string]QuotaAccount{
		"anthropic": {Provider: "anthropic", Quotas: map[string]float64{"5h": 20}, Now: now},
		"google":    {Provider: "google", Quotas: map[string]float64{"5h": 20}, Now: now},
	}
	arb := NewDefaultArbiter()

	if cat := arb.Category(catalog, StandardRank, nil); len(cat) != 2 {
		t.Fatalf("Category(standard) = %+v, want 2 models", cat)
	}
	if choice := arb.Choose(catalog, accounts, StandardRank, nil); choice == nil || choice.Model.ID != "model-range" {
		t.Fatalf("Choose(standard) = %+v, want model-range (declaration order)", choice)
	}
	if choice := arb.Choose(catalog, accounts, AdvancedRank, nil); choice == nil || choice.Model.ID != "model-range" {
		t.Fatalf("Choose(advanced) = %+v, want model-range", choice)
	}

	// Fallback must not re-suggest a model that already serves rank via up_to.
	saturatedAccounts := map[string]QuotaAccount{
		"anthropic": {Provider: "anthropic", Quotas: map[string]float64{"5h": 100}, Now: now},
		"google":    {Provider: "google", Quotas: map[string]float64{"5h": 10}, Now: now},
	}
	fb := arb.Fallback(catalog, saturatedAccounts, StandardRank, nil)
	if fb == nil || fb.Model.ID != "model-exp" {
		t.Fatalf("Fallback(standard) = %+v, want model-exp (not ranged model that already serves standard)", fb)
	}

	// EvaluateLevelCandidates includes the up_to model on every rank it serves.
	stdChoice := arb.Choose(catalog, accounts, StandardRank, nil)
	cands := arb.EvaluateLevelCandidates(catalog, nil, accounts, StandardRank, stdChoice, false, nil)
	foundSelected := false
	for _, c := range cands {
		if c.ModelID == "model-range" && c.Selected && c.Reason == "best_quota" {
			foundSelected = true
		}
	}
	if !foundSelected {
		t.Fatalf("EvaluateLevelCandidates(standard) must show model-range as selected: %+v", cands)
	}

	// ApplyUserLevelOverrides clears UpToRank = 0 when moved, and excludes on disable (Rank = 0).
	movedOv := []UserLevelOverride{{Tool: "claude-code", ModelID: "model-range", Rank: BasicRank}}
	moved := ApplyUserLevelOverrides(catalog, movedOv, false)
	if moved[0].Rank != BasicRank || moved[0].UpToRank != 0 {
		t.Fatalf("moved model = %+v, want Rank=BasicRank UpToRank=0", moved[0])
	}
	if moved[0].ServesRank(StandardRank) {
		t.Fatal("overridden model must no longer serve StandardRank")
	}
	if cat := arb.Category(moved, AdvancedRank, nil); len(cat) != 0 {
		t.Fatalf("Category(advanced) after move override = %+v, want empty", cat)
	}

	disabledOv := []UserLevelOverride{{Tool: "claude-code", ModelID: "model-range", Rank: 0}}
	disabled := ApplyUserLevelOverrides(catalog, disabledOv, false)
	for _, m := range disabled {
		if m.ID == "model-range" {
			t.Fatalf("disabled up_to model must be excluded from effective catalog")
		}
	}
	disabledCands := arb.EvaluateLevelCandidates(catalog, disabledOv, accounts, StandardRank, nil, false, nil)
	foundDisabled := false
	for _, c := range disabledCands {
		if c.ModelID == "model-range" && c.Reason == "disabled" {
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("EvaluateLevelCandidates(standard) must report disabled for up_to model: %+v", disabledCands)
	}
}
