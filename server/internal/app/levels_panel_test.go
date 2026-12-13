package app

import (
	"slices"
	"testing"
	"time"

	"agora/server/internal/domain"
)

func levelsPanelWindow(account int64, scope, name string, used float64, at time.Time, resetIn time.Duration) domain.QuotaWindow {
	reset := at.Add(resetIn)
	return domain.QuotaWindow{
		ToolAccountID: account, Scope: scope, WindowName: name,
		Utilization: &used, ResetsAt: &reset, MeasuredAt: at,
	}
}

// levelsPanelBoard is a board with Anthropic, Google and a Z.ai subscription,
// each with a measured week.
func levelsPanelBoard(now time.Time, usedWeek map[string]float64) *arbitrationBoard {
	b := &arbitrationBoard{
		now:          now,
		arb:          domain.NewDefaultArbiter(),
		quotasByProv: map[string][]domain.QuotaWindow{},
		accounts:     map[string]domain.QuotaAccount{},
	}
	for i, prov := range []string{"anthropic", "google", "zai"} {
		id := int64(i + 1)
		b.toolAccounts = append(b.toolAccounts, domain.ToolAccount{ID: id, Provider: prov, Label: prov})
		b.quotasByProv[prov] = []domain.QuotaWindow{
			levelsPanelWindow(id, "", "week", usedWeek[prov], now, 3*24*time.Hour),
		}
		b.accounts[prov] = buildQuotaAccount(prov, b.quotasByProv[prov], now)
	}
	b.arb.Unknown = map[string]bool{"openai": true}
	b.catalog = domain.ShippedModels()
	b.models = domain.ShippedModels()
	return b
}

func levelsPanelAccountByProvider(t *testing.T, list []LevelsPanelAccount, provider string) LevelsPanelAccount {
	t.Helper()
	for _, a := range list {
		if a.Provider == provider {
			return a
		}
	}
	t.Fatalf("no account line for %s in %+v", provider, list)
	return LevelsPanelAccount{}
}

func TestLevelsPanelShowsTheModelReallyPicked(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 100, "zai": 100})

	for _, rank := range domain.AllLevelRanks {
		lv := b.panelLevel(rank)
		selected, reason := b.pick(rank)
		if selected == nil || lv.Chosen == nil {
			t.Fatalf("rank %d: nothing picked: pick=%+v panel=%+v", rank, selected, lv.Chosen)
		}
		if lv.Chosen.Model != selected.Model.ID || lv.Chosen.Effort != selected.Model.Effort || lv.Reason != reason {
			t.Fatalf("rank %d: panel says %+v (%s), arbitration picks %+v (%s)", rank, lv.Chosen, lv.Reason, selected.Model, reason)
		}
	}

	// One model serves two levels: the effort tells them apart, candidates included.
	expert := b.panelLevel(domain.ExpertRank)
	if expert.Chosen.Provider != "anthropic" || expert.Chosen.Effort != "high" {
		t.Fatalf("expert = %+v, want the Anthropic model at high effort", expert.Chosen)
	}
	if c := expert.Candidates[0]; !c.Selected || c.Effort != "high" {
		t.Fatalf("first expert candidate = %+v, want the one picked, at high effort", c)
	}
}

func TestLevelsPanelFallbackHasNoWinningCandidate(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	// Only one advanced model left: the expert level falls back on it.
	var kept []domain.AvailableModel
	for _, m := range b.models {
		if m.Account == "google" && m.Rank == domain.AdvancedRank {
			kept = append(kept, m)
		}
	}
	b.models = kept

	lv := b.panelLevel(domain.ExpertRank)
	if lv.Reason != "fallback" || lv.Chosen == nil || lv.Chosen.Rank != domain.AdvancedRank {
		t.Fatalf("expert level = %+v (%s), want a fallback on an advanced model", lv.Chosen, lv.Reason)
	}
	for _, c := range lv.Candidates {
		if c.Selected {
			t.Fatalf("candidate %s is marked as picked on a fallback", c.ModelID)
		}
	}
}

func TestLevelsPanelAccountsOrder(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 90, "google": 5, "zai": 30})
	// An account whose filling is unknown is never shown.
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: 8, Provider: "openai"}, domain.ToolAccount{ID: 9, Provider: "unmeasured"})
	b.quotasByProv["openai"] = []domain.QuotaWindow{levelsPanelWindow(8, "", "week", 100, now, -time.Hour)}

	got := b.panelAccounts(nil)
	if len(got) != 3 {
		t.Fatalf("accounts = %+v, want 3 lines", got)
	}
	for i, a := range got {
		if a.Order != i+1 || a.State != "active" {
			t.Fatalf("line %d = %+v, want order %d and active", i, a, i+1)
		}
		if i > 0 && *got[i-1].Filling > *a.Filling {
			t.Fatalf("accounts not by rising filling: %+v", got)
		}
	}
	if last := got[2]; last.Provider != "anthropic" || last.Used == nil || *last.Used != 90 {
		t.Fatalf("last account = %+v, want anthropic at 90", last)
	}

	// Taken out of arbitration: last, without a place.
	b.arb.Suspended = map[string]bool{"google": true}
	got = b.panelAccounts(nil)
	if last := got[2]; last.Provider != "google" || last.State != "suspended" || last.Order != 0 {
		t.Fatalf("suspended account = %+v, want google last without a place", last)
	}
	if got[0].Order != 1 || got[1].Order != 2 {
		t.Fatalf("places = %d, %d, want 1, 2", got[0].Order, got[1].Order)
	}
}

// The panel follows the weights, and a subscription without a reading keeps its line.
func TestLevelsPanelAccountsFollowWeights(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 40, "google": 30, "zai": 50})
	b.toolAccounts = append(b.toolAccounts, domain.ToolAccount{ID: 7, Provider: "cursor", Label: "cursor"})
	b.models = append(b.models, domain.AvailableModel{ID: "claude-sonnet-5-5-medium", Rank: domain.StandardRank, Account: "cursor", Tool: "cursor-agent"})
	b.catalog = b.models
	b.toolAccounts[0].Weight = domain.WeightMore
	b.arb.Weights = domain.LaunchWeights(b.toolAccounts)

	got := b.panelAccounts(nil)
	var order []string
	for _, a := range got {
		order = append(order, a.Provider)
	}
	if want := []string{"anthropic", "google", "zai", "cursor"}; !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if a := got[0]; a.ID != 1 || a.Weight != domain.WeightMore || a.Filling == nil || *a.Filling != 40 {
		t.Fatalf("anthropic = %+v, want its own filling and its weight", a)
	}
	if got[3].Filling != nil {
		t.Fatalf("cursor filling = %v, want none without a reading", *got[3].Filling)
	}
	if next, _ := b.pick(domain.StandardRank); next == nil || next.Model.Account != "anthropic" {
		t.Fatalf("next launch = %+v, want anthropic", next)
	}
}

// The panel does not announce a supervised subscription, which most projects refuse, unless
// nothing else serves the level.
func TestLevelsPanelLeavesSupervisedSubscriptionsOut(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 60, "google": 50, "zai": 50})
	supervised := domain.AvailableModel{ID: "claude-sonnet-5-5-medium", Rank: domain.StandardRank, Account: "cursor", Tool: "cursor-agent"}
	b.toolAccounts = append(b.toolAccounts, domain.ToolAccount{ID: 7, Provider: "cursor", Label: "cursor", Supervised: true})
	b.models = append(b.models, supervised)
	b.catalog = b.models
	b.quotasByProv["cursor"] = []domain.QuotaWindow{levelsPanelWindow(7, "", "month", 5, now, 9*24*time.Hour)}
	b.accounts["cursor"] = buildQuotaAccount("cursor", b.quotasByProv["cursor"], now)

	if next, _ := b.pick(domain.StandardRank); next == nil || next.Model.Account != "cursor" {
		t.Fatalf("a project without restriction gets %+v, want cursor", next)
	}
	if lv := b.usualBoard(domain.StandardRank).panelLevel(domain.StandardRank); lv.Chosen == nil || lv.Chosen.Provider != "google" {
		t.Fatalf("the panel shows %+v, want google", lv.Chosen)
	}
	if a := levelsPanelAccountByProvider(t, b.panelAccounts(nil), "cursor"); a.State != "active" {
		t.Fatalf("cursor = %+v, want its card kept", a)
	}

	b.models = []domain.AvailableModel{supervised}
	if lv := b.usualBoard(domain.StandardRank).panelLevel(domain.StandardRank); lv.Chosen == nil || lv.Chosen.Provider != "cursor" {
		t.Fatalf("alone, the panel shows %+v, want cursor", lv.Chosen)
	}
}

func TestLevelsPanelFillingHistory(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 40, "google": 5, "zai": 30})
	old := levelsPanelWindow(1, "", "week", 10, now.Add(-30*time.Hour), 4*24*time.Hour)
	history := append([]domain.QuotaWindow{old}, b.quotasByProv["anthropic"]...)

	a := levelsPanelAccountByProvider(t, b.panelAccounts(history), "anthropic")
	if want := int(levelsPanelSpan/levelsPanelStep) + 1; len(a.History) != want {
		t.Fatalf("history has %d points, want %d", len(a.History), want)
	}
	if a.History[0] != nil {
		t.Fatalf("first point = %v, want none before the first measure", *a.History[0])
	}
	last := a.History[len(a.History)-1]
	if last == nil || a.Filling == nil || *last != *a.Filling {
		t.Fatalf("last point = %v, want the filling shown now (%v)", last, a.Filling)
	}
	if a.Trend24h == nil {
		t.Fatal("a measure older than 24 hours gives a trend")
	}

	// Without a measure that old, no trend is invented.
	a = levelsPanelAccountByProvider(t, b.panelAccounts(b.quotasByProv["anthropic"]), "anthropic")
	if a.Trend24h != nil {
		t.Fatalf("trend = %v, want none", *a.Trend24h)
	}
}

func TestLevelsPanelLongestWindow(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	windows := []domain.QuotaWindow{
		levelsPanelWindow(1, "", "5h", 95, now, time.Hour),
		levelsPanelWindow(1, "", "week", 20, now, 24*time.Hour),
		levelsPanelWindow(1, "other", "week", 70, now, 24*time.Hour),
	}
	used, reset := longestWindow(windows, []string{""}, now)
	if used == nil || *used != 20 || reset == nil {
		t.Fatalf("longest window = %v %v, want the week at 20", used, reset)
	}
	// Once reset, the last measure no longer says anything.
	if used, _ = longestWindow(windows, []string{""}, now.Add(48*time.Hour)); used != nil {
		t.Fatalf("used = %v after the reset, want none", *used)
	}
}

func TestLevelsPanelModels(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	b.arb.Suspended = map[string]bool{"anthropic": true}
	b.overrides = []domain.UserLevelOverride{
		{Tool: "claude-code", ModelID: "claude-sonnet-5-5", Rank: 0},
		{Tool: "claude-code", ModelID: "claude-opus-5-5", Rank: domain.StandardRank},
	}
	got := map[string]LevelsPanelModel{}
	for _, m := range b.panelModels([]domain.Installation{{
		Tool: "claude-code", Capabilities: []byte(`{"models":["claude-haiku-5-5","claude-sonnet-5-5","claude-opus-5-5","claude-extra-1","default"]}`),
	}}) {
		got[m.Model] = m
	}
	// Suspended or not, the list says what the subscription gives.
	for id, want := range map[string][3]int{
		"claude-haiku-5-5":     {domain.BasicRank, domain.BasicRank, 1},
		"claude-sonnet-5-5":    {0, domain.StandardRank, 0},
		"claude-opus-5-5":      {domain.StandardRank, domain.AdvancedRank, 1},
		"claude-opus-5-5-high": {domain.ExpertRank, domain.ExpertRank, 1},
		"claude-extra-1":       {0, 0, 0},
	} {
		m, ok := got[id]
		if !ok || m.Rank != want[0] || m.DefaultRank != want[1] || m.Current != (want[2] == 1) || m.Provider != "anthropic" {
			t.Errorf("%s = %+v (listed: %v), want rank %d, default %d, current %d", id, m, ok, want[0], want[1], want[2])
		}
	}
	if len(got) != 5 {
		t.Errorf("models = %+v, want 5", got)
	}
}

func TestLevelsPanelModelsNoMultiAccountLeakage(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	opencodeID := int64(101)
	openrouterID := int64(102)
	localID := int64(103)
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: opencodeID, Provider: "opencode", Label: "OpenCode Zen", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		domain.ToolAccount{ID: openrouterID, Provider: "openrouter", Label: "OpenRouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		domain.ToolAccount{ID: localID, Provider: "local-llm", Label: "Local GPU", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
	)
	inst := domain.Installation{
		Tool:          "opencode",
		ToolAccountID: &opencodeID,
		// Union of all accounts' models as reported on the installation capabilities.
		Capabilities: []byte(`{"models":["opencode/big-pickle","openrouter/qwen-free","local-llm/qwen-32b"]}`),
		Accounts: []domain.InstallationAccount{
			{ToolAccountID: opencodeID, Models: []byte(`["opencode/big-pickle"]`)},
			{ToolAccountID: openrouterID, Models: []byte(`["openrouter/qwen-free"]`)},
			{ToolAccountID: localID, Models: []byte(`["local-llm/qwen-32b"]`)},
		},
	}

	models := b.panelModels([]domain.Installation{inst})
	byProv := map[string][]string{}
	for _, m := range models {
		byProv[m.Provider] = append(byProv[m.Provider], m.Model)
	}
	if !slices.Equal(byProv["opencode"], []string{"opencode/big-pickle"}) {
		t.Fatalf("opencode models = %v, want only [opencode/big-pickle] (no leakage from secondary accounts)", byProv["opencode"])
	}
	if !slices.Equal(byProv["openrouter"], []string{"openrouter/qwen-free"}) {
		t.Fatalf("openrouter models = %v, want [openrouter/qwen-free]", byProv["openrouter"])
	}
	if !slices.Equal(byProv["local-llm"], []string{"local-llm/qwen-32b"}) {
		t.Fatalf("local-llm models = %v, want [local-llm/qwen-32b]", byProv["local-llm"])
	}
}
