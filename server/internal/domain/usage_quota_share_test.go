package domain

import (
	"math"
	"testing"
	"time"
)

func TestExtendedUsageWindowsAndCustomWindow(t *testing.T) {
	t.Parallel()
	if w := ParseUsageWindow("30d"); w.Name != "30d" || w.Bars() != 60 {
		t.Fatalf("ParseUsageWindow(30d) = %+v (bars=%d), want 60", w, w.Bars())
	}
	if w := ParseUsageWindow("90d"); w.Name != "90d" || w.Bars() != 90 {
		t.Fatalf("ParseUsageWindow(90d) = %+v (bars=%d), want 90", w, w.Bars())
	}

	base := time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)
	custom := BuildCustomUsageWindow("custom", base, base.Add(12*time.Hour))
	if custom.Name != "custom" || custom.Bars() < 12 || custom.Bars() > 96 {
		t.Fatalf("BuildCustomUsageWindow(12h) = %+v (bars=%d)", custom, custom.Bars())
	}

	oldest := base.Add(-45 * 24 * time.Hour)
	since, allWin := BuildAllUsageWindow(&oldest, base)
	if !since.Equal(oldest) || allWin.Name != "all" || allWin.Bars() > 96 {
		t.Fatalf("BuildAllUsageWindow(45d) = since=%v win=%+v bars=%d", since, allWin, allWin.Bars())
	}
}

func TestComputePositiveQuotaDeltaHandlesResetsAndDrops(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)
	r1 := t0.Add(24 * time.Hour)
	r2 := t0.Add(48 * time.Hour)

	samples := []QuotaHistorySample{
		{ToolAccountID: 1, Provider: "google", Scope: "gemini", Window: "week", Utilization: 30, ResetsAt: &r1, MeasuredAt: t0},
		{ToolAccountID: 1, Provider: "google", Scope: "gemini", Window: "week", Utilization: 42, ResetsAt: &r1, MeasuredAt: t0.Add(time.Hour)},
		// Slight reading jitter down -> ignored.
		{ToolAccountID: 1, Provider: "google", Scope: "gemini", Window: "week", Utilization: 41, ResetsAt: &r1, MeasuredAt: t0.Add(2 * time.Hour)},
		{ToolAccountID: 1, Provider: "google", Scope: "gemini", Window: "week", Utilization: 51, ResetsAt: &r1, MeasuredAt: t0.Add(3 * time.Hour)},
		// Window rollover: reset to 5% -> +5% counted cleanly.
		{ToolAccountID: 1, Provider: "google", Scope: "gemini", Window: "week", Utilization: 5, ResetsAt: &r2, MeasuredAt: t0.Add(4 * time.Hour)},
		{ToolAccountID: 1, Provider: "google", Scope: "gemini", Window: "week", Utilization: 8, ResetsAt: &r2, MeasuredAt: t0.Add(5 * time.Hour)},
	}
	got := ComputePositiveQuotaDelta(samples)
	// (42-30) + (51-41) + 5 + (8-5) = 12 + 10 + 5 + 3 = 30.
	if math.Abs(got-30.0) > 0.01 {
		t.Fatalf("ComputePositiveQuotaDelta = %v, want 30", got)
	}
}

func TestComputeAccountQuotaDeltasIgnoresGoogleSecondaryPool(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)
	r1 := t0.Add(5 * 24 * time.Hour)
	samples := []QuotaHistorySample{
		{ToolAccountID: 10, Provider: "google", Scope: "gemini", Window: "week", Utilization: 30, ResetsAt: &r1, MeasuredAt: t0},
		{ToolAccountID: 10, Provider: "google", Scope: "gemini", Window: "week", Utilization: 51, ResetsAt: &r1, MeasuredAt: t0.Add(2 * time.Hour)},
		{ToolAccountID: 10, Provider: "google", Scope: "claude_gpt", Window: "week", Utilization: 10, ResetsAt: &r1, MeasuredAt: t0},
		{ToolAccountID: 10, Provider: "google", Scope: "claude_gpt", Window: "week", Utilization: 100, ResetsAt: &r1, MeasuredAt: t0.Add(2 * time.Hour)},
		// Unmeasured provider ignored.
		{ToolAccountID: 20, Provider: "opencode", Scope: "", Window: "day", Utilization: 0, MeasuredAt: t0},
		{ToolAccountID: 20, Provider: "opencode", Scope: "", Window: "day", Utilization: 100, MeasuredAt: t0.Add(time.Hour)},
	}
	deltas := ComputeAccountQuotaDeltas(samples)
	if len(deltas) != 1 {
		t.Fatalf("expected 1 measurable delta, got %+v", deltas)
	}
	if d := deltas[10]; d.DeltaPct != 21.0 || d.Scope != "gemini" || d.UncertaintyPct != 20 {
		t.Fatalf("unexpected google delta: %+v", d)
	}
}

func TestAttributeSessionQuotaSharesWeightsByTierAndActiveTokens(t *testing.T) {
	t.Parallel()
	accID := int64(10)
	deltas := map[int64]AccountQuotaDelta{
		10: {AccountID: 10, Provider: "google", Scope: "gemini", Window: "week", DeltaPct: 20.0, UncertaintyPct: 20},
	}
	sessions := []SessionWeightInput{
		// Expert session with 1000 in + 1000 out -> raw=6000, x2.0 = 12000.
		{SessionID: 1, ToolAccountID: &accID, Provider: "google", Level: "expert", Input: 1000, Output: 1000},
		// Standard session with 1000 in + 1000 out -> raw=6000, x1.0 = 6000.
		{SessionID: 2, ToolAccountID: &accID, Provider: "google", Level: "standard", Input: 1000, Output: 1000},
		// Unmatched unmeasured provider -> no share.
		{SessionID: 3, Provider: "opencode", Level: "standard", Input: 5000, Output: 5000},
	}
	shares, byProv := AttributeSessionQuotaShares(deltas, sessions)
	if _, ok := shares[3]; ok {
		t.Fatalf("unmeasured opencode session should not receive quota share: %+v", shares)
	}
	// Session 1 should get 2/3 of 20% = 13.33%, Session 2 gets 1/3 = 6.67%.
	if math.Abs(shares[1]-13.33) > 0.02 || math.Abs(shares[2]-6.67) > 0.02 {
		t.Fatalf("unexpected shares: %+v", shares)
	}
	if byProv["google"].WeightedTotal != 18000 {
		t.Fatalf("unexpected provider weighted total: %+v", byProv["google"])
	}
}

func TestResolveUsageSessionProviderDistinguishesOpenCodeAccounts(t *testing.T) {
	t.Parallel()
	if got := ResolveUsageSessionProvider("opencode", "opencode/muse-ember-1.1-free", "opencode", "opencode"); got != "opencode" {
		t.Fatalf("bound opencode account resolved to %q", got)
	}
	if got := ResolveUsageSessionProvider("", "opencode/muse-ember-1.1-free", "opencode", "opencode"); got != "opencode" {
		t.Fatalf("unbound opencode model resolved to %q", got)
	}
	if got := ResolveUsageSessionProvider("", "openrouter/openrouter/free", "opencode", "opencode"); got != "openrouter" {
		t.Fatalf("unbound openrouter model resolved to %q", got)
	}
	if got := ResolveUsageSessionProvider("", "local/qwen", "opencode", "opencode"); got != "local" {
		t.Fatalf("unbound local model resolved to %q", got)
	}
	if got := ResolveUsageSessionProvider("google", "gemini-4-neon-high", "gemini", "gemini"); got != "google" {
		t.Fatalf("google resolved to %q", got)
	}
}

// On a local subscription the model's prefix is the endpoint's id (ep0), not
// a provider name: a multi-provider tool's session carrying ep0/qwen4-35b-a3b
// draws on "local", never on the tool's default provider. Remote prefixes and
// bare ids are unchanged.
func TestResolveUsageSessionProviderEndpointPrefixIsLocal(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"opencode", "pi", "dsh"} {
		if got := ResolveUsageSessionProvider("", "ep0/qwen4-35b-a3b", tool, tool); got != "local" {
			t.Fatalf("%s: endpoint-prefixed model resolved to %q, want local", tool, got)
		}
		if got := ResolveUsageSessionProvider("", "openrouter/openrouter/free", tool, tool); got != "openrouter" {
			t.Fatalf("%s: openrouter model resolved to %q, want openrouter", tool, got)
		}
		if got := ResolveUsageSessionProvider("", "opencode/muse-ember-1.1-free", tool, tool); got != "opencode" {
			t.Fatalf("%s: opencode model resolved to %q, want opencode", tool, got)
		}
		// a bare id keeps the tool's own default
		if got := ResolveUsageSessionProvider("", "qwen4-35b-a3b", tool, tool); got != ProviderOfTool(tool) {
			t.Fatalf("%s: bare model resolved to %q, want the tool default %q", tool, got, ProviderOfTool(tool))
		}
	}
	// the bound account provider still wins over everything
	if got := ResolveUsageSessionProvider("local", "ep0/qwen4-35b-a3b", "pi", "pi"); got != "local" {
		t.Fatalf("bound local account resolved to %q", got)
	}
}
