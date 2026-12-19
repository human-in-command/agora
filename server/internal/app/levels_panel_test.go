package app

import (
	"slices"
	"testing"
	"testing/fstest"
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

// The panel exposes each subscription's effective billing tier, as the ordered
// automatic choice sees it: a local endpoint, an operator override, or the paid default.
func TestLevelsPanelAccountBillingTier(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	// anthropic: no tier recorded, defaults to paid. google: a local endpoint. zai: paid
	// overridden to free by the operator.
	b.toolAccounts[1].Type = domain.AccountTypeLocal
	b.toolAccounts[1].BillingTier = domain.BillingTierLocal
	b.toolAccounts[2].BillingTier = domain.BillingTierPaid
	b.toolAccounts[2].BillingTierOverride = domain.BillingTierFree
	// Two accounts of one provider, an old paid one first: the panel shows the tier
	// arbitration orders on, the provider's best, not the first account found.
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: 31, Provider: "duo", Label: "Duo old"},
		domain.ToolAccount{ID: 32, Provider: "duo", Label: "Duo free", BillingTier: domain.BillingTierFree},
	)
	b.models = append(b.models, domain.AvailableModel{ID: "m-duo", Rank: domain.StandardRank, Account: "duo", Tool: "opencode"})

	tiers := map[string]domain.BillingTier{}
	for _, a := range b.panelAccounts(nil) {
		tiers[a.Provider] = a.BillingTier
	}
	want := map[string]domain.BillingTier{
		"anthropic": domain.BillingTierPaid,  // no tier recorded
		"google":    domain.BillingTierLocal, // local endpoints stay local
		"zai":       domain.BillingTierFree,  // the override wins over the detected paid tier
		"duo":       domain.BillingTierFree,  // the provider's best account tier
	}
	for prov, w := range want {
		if tiers[prov] != w {
			t.Fatalf("account %s billing tier = %q, want %q", prov, tiers[prov], w)
		}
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
	}
	b.choices = []domain.LevelModelChoice{
		{Tool: "claude-code", Provider: "anthropic", LevelRank: domain.StandardRank, ModelID: "claude-opus-5-5"},
	}
	got := map[string]LevelsPanelModel{}
	for _, m := range b.panelModels([]domain.Installation{{
		Tool: "claude-code", Capabilities: []byte(`{"models":["claude-haiku-5-5","claude-sonnet-5-5","claude-opus-5-5","claude-extra-1","default"]}`),
	}}) {
		got[m.Model] = m
	}
	// Suspended or not, the list says what the subscription gives.
	for id, want := range map[string][3]int{
		"claude-haiku-5-5":      {domain.BasicRank, domain.BasicRank, 1},
		"claude-haiku-5-5-high": {0, domain.StandardRank, 0}, // standard is chosen for opus: haiku-high only runs when named
		"claude-sonnet-5-5":     {0, domain.AdvancedRank, 0}, // legacy rank-0 disable
		"claude-opus-5-5":       {domain.StandardRank, domain.AdvancedRank, 1},
		"claude-opus-5-5-high":  {domain.ExpertRank, domain.ExpertRank, 1},
		"claude-extra-1":        {0, 0, 0},
	} {
		m, ok := got[id]
		if !ok || m.Rank != want[0] || m.DefaultRank != want[1] || m.Current != (want[2] == 1) || m.Provider != "anthropic" {
			t.Errorf("%s = %+v (listed: %v), want rank %d, default %d, current %d", id, m, ok, want[0], want[1], want[2])
		}
	}
	if len(got) != 6 {
		t.Errorf("models = %+v, want 6", got)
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
		Capabilities: []byte(`{"models":["opencode/muse-ember-1.1-free","openrouter/qwen-free","local-llm/qwen-32b"]}`),
		Accounts: []domain.InstallationAccount{
			{ToolAccountID: opencodeID, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
			{ToolAccountID: openrouterID, Models: []byte(`["openrouter/qwen-free"]`)},
			{ToolAccountID: localID, Models: []byte(`["local-llm/qwen-32b"]`)},
		},
	}

	models := b.panelModels([]domain.Installation{inst})
	byProv := map[string][]string{}
	for _, m := range models {
		byProv[m.Provider] = append(byProv[m.Provider], m.Model)
	}
	if !slices.Equal(byProv["opencode"], []string{"muse-ember-1.1-free"}) {
		t.Fatalf("opencode models = %v, want only [muse-ember-1.1-free] (no leakage from secondary accounts)", byProv["opencode"])
	}
	if !slices.Equal(byProv["openrouter"], []string{"openrouter/qwen-free"}) {
		t.Fatalf("openrouter models = %v, want [openrouter/qwen-free]", byProv["openrouter"])
	}
	if !slices.Equal(byProv["local-llm"], []string{"local-llm/qwen-32b"}) {
		t.Fatalf("local-llm models = %v, want [local-llm/qwen-32b]", byProv["local-llm"])
	}
}

func TestLevelsPanelUpToServesLevelsWithoutFallbackBadge(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	ranged := domain.AvailableModel{
		ID:       "claude-haiku-5-5",
		Rank:     domain.BasicRank,
		UpToRank: domain.AdvancedRank,
		Account:  "anthropic",
		Tool:     "claude-code",
	}
	b.catalog = []domain.AvailableModel{ranged}
	b.models = []domain.AvailableModel{ranged}

	for _, rank := range []int{domain.BasicRank, domain.StandardRank, domain.AdvancedRank} {
		lv := b.panelLevel(rank)
		if lv.Reason != "best_quota" || lv.Chosen == nil || lv.Chosen.Model != "claude-haiku-5-5" || lv.Chosen.Rank != rank {
			t.Fatalf("rank %d: panelLevel = %+v (reason=%q), want best_quota with chosen.Rank=%d", rank, lv.Chosen, lv.Reason, rank)
		}
		if len(lv.Candidates) != 1 || !lv.Candidates[0].Selected || lv.Candidates[0].Reason != "best_quota" {
			t.Fatalf("rank %d: candidates = %+v, want single selected candidate", rank, lv.Candidates)
		}
	}

	// Above up_to (expert): genuine fallback badge with base rank.
	expert := b.panelLevel(domain.ExpertRank)
	if expert.Reason != "fallback" || expert.Chosen == nil || expert.Chosen.Rank != domain.BasicRank {
		t.Fatalf("expert = %+v (reason=%q), want fallback with base rank basic", expert.Chosen, expert.Reason)
	}
	for _, c := range expert.Candidates {
		if c.Selected {
			t.Fatalf("expert fallback must not mark candidate %s as selected", c.ModelID)
		}
	}

	// panelModels marks an up_to model Current=true when it wins on an up_to rank
	// even if another model wins on its base rank.
	t.Cleanup(func() { domain.LoadInstanceModels(fstest.MapFS{}) })
	_, problems := domain.LoadInstanceModels(fstest.MapFS{
		"claude-code.json": &fstest.MapFile{Data: []byte(`{"provider":"anthropic","models":[
			{"model":"claude-first-1","level":"basic"},
			{"model":"claude-range-1","level":"basic","up_to":"standard"}
		]}`)},
	})
	if len(problems) != 0 {
		t.Fatalf("LoadInstanceModels problems: %v", problems)
	}
	gotModels := map[string]LevelsPanelModel{}
	for _, m := range b.panelModels([]domain.Installation{{
		Tool:         "claude-code",
		Capabilities: []byte(`{"models":["claude-first-1","claude-range-1"]}`),
	}}) {
		gotModels[m.Model] = m
	}
	if rm, ok := gotModels["claude-range-1"]; !ok || !rm.Current || rm.Rank != domain.BasicRank || rm.DefaultRank != domain.BasicRank {
		t.Fatalf("claude-range-1 = %+v (listed=%v), want Current=true Rank=BasicRank", rm, ok)
	}
	if gotModels["claude-range-1"].UpToRank != domain.StandardRank {
		t.Fatalf("claude-range-1 up_to_rank = %d, want StandardRank", gotModels["claude-range-1"].UpToRank)
	}
	b.choices = []domain.LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: domain.AdvancedRank, ModelID: "claude-range-1"}}
	for _, m := range b.panelModels([]domain.Installation{{
		Tool: "claude-code", Capabilities: []byte(`{"models":["claude-first-1","claude-range-1"]}`),
	}}) {
		if m.Model == "claude-range-1" && (m.Rank != domain.AdvancedRank || m.UpToRank != domain.StandardRank) {
			t.Fatalf("chosen claude-range-1 = %+v, want advanced rank with its default up_to kept", m)
		}
	}
}

func TestLevelsPanelModelsSuffixOnlyDeclarationKeepsHydrogenMediumStandard(t *testing.T) {
	t.Cleanup(func() { domain.LoadInstanceModels(fstest.MapFS{}) })
	if _, problems := domain.LoadInstanceModels(fstest.MapFS{
		"gemini.json": &fstest.MapFile{Data: []byte(`{"provider":"google","models":[
			{"model":"gemini-4-hydrogen-low","level":"basic"},
			{"model":"gemini-4-hydrogen-medium","level":"standard"}
		]}`)},
	}); len(problems) != 0 {
		t.Fatalf("LoadInstanceModels problems: %v", problems)
	}
	b := levelsPanelBoard(time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC), map[string]float64{"google": 10})
	models := b.panelModels([]domain.Installation{{
		Tool: "gemini", Capabilities: []byte(`{"models":["gemini-4-hydrogen-medium"]}`),
	}})
	for _, m := range models {
		if m.Model == "gemini-4-hydrogen-medium" && m.Rank == domain.StandardRank && m.DefaultRank == domain.StandardRank {
			return
		}
	}
	t.Fatalf("panelModels did not expose gemini-4-hydrogen-medium at standard: %+v", models)
}

func TestLevelsPanelLocalGridBasicFirstAndLocalUnavailable(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	opencodeID := int64(201)
	localID := int64(202)
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: opencodeID, Provider: "opencode", Label: "OpenCode Zen", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		domain.ToolAccount{ID: localID, Provider: "local-llm", Label: "Local GPU", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
	)
	b.arb.AccountTiers = domain.BillingTiersOf(b.toolAccounts)
	insts := []domain.Installation{
		{
			Tool:          "opencode",
			ToolAccountID: &opencodeID,
			Capabilities:  []byte(`{"models":["opencode/muse-ember-1.1-free","local-llm/qwen4-35b-a3b"]}`),
			Accounts: []domain.InstallationAccount{
				{ToolAccountID: opencodeID, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
				{ToolAccountID: localID, Models: []byte(`["local-llm/qwen4-35b-a3b"]`)},
			},
		},
		{
			Tool:         "claude-code",
			Capabilities: []byte(`{"models":["claude-haiku-5-5"]}`),
		},
	}
	b.catalog = domain.ExpandLocalGridModels(domain.ModelsFor(insts), b.toolAccounts)
	b.models = resolveArbitrableModelsForAccounts(insts, b.toolAccounts, nil, nil)

	// Local endpoint ranks #1 on basic when healthy.
	basic := b.panelLevel(domain.BasicRank)
	if basic.Reason != "best_quota" || basic.Chosen == nil || basic.Chosen.Provider != "local-llm" || basic.Chosen.Model != "local-llm/qwen4-35b-a3b" {
		t.Fatalf("basic = %+v (reason=%q), want local-llm/qwen4-35b-a3b", basic.Chosen, basic.Reason)
	}

	// panelModels exposes the expanded local grid model with DefaultRank=BasicRank and Current=true.
	foundLocalModel := false
	for _, m := range b.panelModels(insts) {
		if m.Provider == "local-llm" && m.Model == "qwen4-35b-a3b" {
			foundLocalModel = true
			if m.DefaultRank != domain.BasicRank || m.Rank != domain.BasicRank || !m.Current {
				t.Fatalf("local panelModel = %+v, want rank=basic default=basic current=true", m)
			}
		}
	}
	if !foundLocalModel {
		t.Fatalf("local-llm qwen4-35b-a3b missing from panelModels")
	}

	// When LocalUnavailable is set, local-llm is excluded and OpenCode Zen free takes over.
	b.arb.LocalUnavailable["local-llm"] = "local_full"
	basicFull := b.panelLevel(domain.BasicRank)
	if basicFull.Reason != "best_quota" || basicFull.Chosen == nil || basicFull.Chosen.Provider != "opencode" || basicFull.Chosen.Model != "opencode/muse-ember-1.1-free" {
		t.Fatalf("basic with local_full = %+v (reason=%q), want opencode/muse-ember-1.1-free", basicFull.Chosen, basicFull.Reason)
	}
	foundFullReason := false
	for _, c := range basicFull.Candidates {
		if c.Provider == "local-llm" && c.ModelID == "qwen4-35b-a3b" && c.Reason == "local_full" && !c.Eligible && !c.Selected {
			foundFullReason = true
		}
	}
	if !foundFullReason {
		t.Fatalf("expected local-llm qwen4-35b-a3b with reason=local_full in candidates: %+v", basicFull.Candidates)
	}
}

func TestLocalGridAccountIsolationAndBareIDRejection(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)

	// (b) Local account without a declared catalog rejects bare "qwen4-35b-a3b".
	localGPUID := int64(301)
	localAccounts := []domain.ToolAccount{
		{ID: localGPUID, Provider: "local-gpu", Label: "Local GPU", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
	}
	undeclaredInsts := []domain.Installation{
		{Tool: "opencode", ToolAccountID: &localGPUID},
	}
	for name, insts := range map[string][]domain.Installation{
		"undeclared opencode": undeclaredInsts,
		"no installations":    nil,
	} {
		for _, m := range resolveArbitrableModelsForAccounts(insts, localAccounts, nil, nil) {
			if m.Account == "local-gpu" || m.Account == "local" {
				t.Fatalf("%s: bare local model must be rejected, got %+v", name, m)
			}
		}
	}

	// (c) Two local accounts: local-gpu (local_full, declaring local-gpu/qwen4-35b-a3b)
	// and local-cpu (empty models) must never leak local-gpu/qwen4-35b-a3b onto local-cpu.
	opencodeID := int64(300)
	localCPUID := int64(302)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: opencodeID, Provider: "opencode", Label: "OpenCode Zen", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		domain.ToolAccount{ID: localGPUID, Provider: "local-gpu", Label: "Local GPU", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
		domain.ToolAccount{ID: localCPUID, Provider: "local-cpu", Label: "Local CPU", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
	)
	b.arb.AccountTiers = domain.BillingTiersOf(b.toolAccounts)
	b.arb.LocalUnavailable["local-gpu"] = "local_full"
	insts := []domain.Installation{
		{
			Tool:          "opencode",
			ToolAccountID: &opencodeID,
			Capabilities:  []byte(`{"models":["opencode/muse-ember-1.1-free","local-gpu/qwen4-35b-a3b"]}`),
			Accounts: []domain.InstallationAccount{
				{ToolAccountID: opencodeID, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
				{ToolAccountID: localGPUID, Models: []byte(`["local-gpu/qwen4-35b-a3b"]`)},
				{ToolAccountID: localCPUID, Models: []byte(`[]`)},
			},
		},
	}
	b.catalog = domain.ExpandLocalGridModels(domain.ModelsFor(insts), b.toolAccounts)
	b.models = resolveArbitrableModelsForAccounts(insts, b.toolAccounts, nil, nil)

	for _, m := range b.models {
		if m.Account == "local-cpu" {
			t.Fatalf("local-gpu model leaked onto empty local-cpu account: %+v", m)
		}
	}
	basic := b.panelLevel(domain.BasicRank)
	if basic.Reason != "best_quota" || basic.Chosen == nil || basic.Chosen.Provider != "opencode" || basic.Chosen.Model != "opencode/muse-ember-1.1-free" {
		t.Fatalf("basic with local-gpu full and local-cpu empty = %+v (reason=%q), want opencode/muse-ember-1.1-free", basic.Chosen, basic.Reason)
	}
}

func TestLevelsPanelModelsOffGridDeclaredModel(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	kiloID := int64(201)
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: kiloID, Provider: "kilo", Label: "Kilo Gateway", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree})
	insts := []domain.Installation{{
		Tool: "opencode",
		Accounts: []domain.InstallationAccount{
			{ToolAccountID: kiloID, Models: []byte(`["kilo/meta/muse-ember-1.1:free"]`)},
		},
	}}
	byModel := func() map[string]LevelsPanelModel {
		out := map[string]LevelsPanelModel{}
		for _, m := range b.panelModels(insts) {
			out[m.Provider+"|"+m.Model] = m
		}
		return out
	}

	// Without any choice, the off-grid declared model serves nothing — exactly
	// the pre-#838 panel, with no line borrowed from another tool/provider.
	b.choices = nil
	if m := byModel()["kilo|kilo/meta/muse-ember-1.1:free"]; len(m.ServesRanks) != 0 {
		t.Fatalf("off-grid declared model without choice must serve nothing, got %v", m.ServesRanks)
	}

	// A choice naming it (bare-matching id) makes it serve its chosen level.
	b.choices = []domain.LevelModelChoice{{Tool: "opencode", Provider: "kilo", LevelRank: domain.StandardRank, ModelID: "openrouter/meta/muse-ember-1.1:free"}}
	if m := byModel()["kilo|kilo/meta/muse-ember-1.1:free"]; len(m.ServesRanks) != 1 || m.ServesRanks[0] != domain.StandardRank || m.Rank != domain.StandardRank {
		t.Fatalf("chosen off-grid declared model = %+v, want serves [20] rank 20", m)
	}
}

// The local subscription whose provider is exactly "local": the declared
// model carries the endpoint's id as prefix (ep0/qwen4-35b-a3b), not
// "local/…". It is offered under that prefix, chosen first at basic while the
// local endpoint has a free place (at standard the free subscription is taken, the
// local model serving basic only), and not chosen when it is full — even though
// another account of the same tool declares a model with the same bare name.
func TestLevelsPanelLocalProviderEndpointPrefix(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	b := levelsPanelBoard(now, map[string]float64{"anthropic": 10, "google": 10, "zai": 10})
	opencodeID := int64(601)
	localID := int64(602)
	orID := int64(603)
	b.toolAccounts = append(b.toolAccounts,
		domain.ToolAccount{ID: opencodeID, Provider: "opencode", Label: "OpenCode Zen", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		domain.ToolAccount{ID: localID, Provider: "local", Label: "Local endpoint", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
		domain.ToolAccount{ID: orID, Provider: "openrouter", Label: "OpenRouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
	)
	b.arb.AccountTiers = domain.BillingTiersOf(b.toolAccounts)
	insts := []domain.Installation{
		{
			Tool:          "opencode",
			ToolAccountID: &opencodeID,
			Capabilities:  []byte(`{"models":["opencode/muse-ember-1.1-free","ep0/qwen4-35b-a3b","openrouter/qwen4-35b-a3b"]}`),
			Accounts: []domain.InstallationAccount{
				{ToolAccountID: opencodeID, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
				{ToolAccountID: localID, Models: []byte(`["ep0/qwen4-35b-a3b"]`)},
				{ToolAccountID: orID, Models: []byte(`["openrouter/qwen4-35b-a3b"]`)},
			},
		},
	}
	b.catalog = domain.ExpandLocalGridModels(domain.ModelsFor(insts), b.toolAccounts)
	b.models = resolveArbitrableModelsForAccounts(insts, b.toolAccounts, nil, nil)

	// offered under the endpoint's prefix, never as the remote same-bare-name model
	foundLocal := false
	for _, m := range b.models {
		if m.Account != "local" {
			continue
		}
		foundLocal = true
		if m.ID != "ep0/qwen4-35b-a3b" {
			t.Fatalf("local model = %q, want the declared ep0/qwen4-35b-a3b (never openrouter/qwen4-35b-a3b)", m.ID)
		}
	}
	if !foundLocal {
		t.Fatalf("the local account's declared model ep0/qwen4-35b-a3b is not offered: %+v", b.models)
	}

	// chosen first at basic while the local endpoint has a free place; at standard the
	// free subscription is taken, the local model serving basic only
	if lv := b.panelLevel(domain.BasicRank); lv.Reason != "best_quota" || lv.Chosen == nil || lv.Chosen.Provider != "local" || lv.Chosen.Model != "ep0/qwen4-35b-a3b" {
		t.Fatalf("basic = %+v (reason=%q), want local ep0/qwen4-35b-a3b first", lv.Chosen, lv.Reason)
	}
	if lv := b.panelLevel(domain.StandardRank); lv.Reason != "best_quota" || lv.Chosen == nil || lv.Chosen.Provider != "opencode" || lv.Chosen.Model != "opencode/muse-ember-1.1-free" {
		t.Fatalf("standard = %+v (reason=%q), want the free opencode/muse-ember-1.1-free, not the local model", lv.Chosen, lv.Reason)
	}

	// not chosen when the local endpoint is full
	b.arb.LocalUnavailable["local"] = "local_full"
	for _, rank := range []int{domain.BasicRank, domain.StandardRank} {
		lv := b.panelLevel(rank)
		if lv.Chosen != nil && lv.Chosen.Provider == "local" {
			t.Fatalf("rank %d: the local endpoint was chosen while full: %+v", rank, lv.Chosen)
		}
	}
}
