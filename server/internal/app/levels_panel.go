package app

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	levelsPanelSpan = 7 * 24 * time.Hour
	levelsPanelStep = 2 * time.Hour
	// levelsPanelRows is read before the context filter; the panel shows fewer.
	levelsPanelRows = 40
)

// LevelsPanelChoice is the model a level gives right now.
type LevelsPanelChoice struct {
	Tool     string
	Model    string
	Effort   string
	Provider string
	Rank     int
}

// LevelsPanelCandidate is one model of a level, and why it is or is not picked.
type LevelsPanelCandidate struct {
	domain.LevelCandidate
	Effort       string
	BillingTier  domain.BillingTier
	RetryAt      *time.Time
	RetryAttempt int
	RetryReason  string
}

// LevelsPanelLevel is one cognitive level. Chosen is nil when nothing can serve
// it; Reason is that of the arbitration ("best_quota", "fallback",
// "saturated_best_quota").
type LevelsPanelLevel struct {
	Rank       int
	Chosen     *LevelsPanelChoice
	Reason     string
	Candidates []LevelsPanelCandidate
}

// LevelsPanelAccount is one subscription and how full it is. Order is its place
// when a model is picked, 0 when it is never picked.
type LevelsPanelAccount struct {
	// ID is one of the accounts of the provider: what is set on it holds for all.
	ID       int64
	Provider string
	Label    string
	Order    int
	State    string
	// BillingTier is the effective billing tier of the account ("local", "free",
	// "paid"): the tier the ordered automatic choice sees.
	BillingTier domain.BillingTier
	Weight      domain.LaunchWeight
	// Filling is nil without a reading.
	Filling *float64
	// Pace is the longest-window pace rounded to 2 decimals, nil without a reading.
	Pace *float64
	// Trend24h is nil without a measure 24 hours ago.
	Trend24h *float64
	// History holds one filling per step over the span, oldest first; nil where
	// nothing was measured yet.
	History      []*float64
	Used         *float64
	ResetsAt     *time.Time
	RetryAt      *time.Time
	RetryAttempt int
	RetryReason  string
}

// LevelsPanelNextLaunch is the subscription the next launch goes to, at the level of a
// launch that names none.
type LevelsPanelNextLaunch struct {
	Level    string
	Provider string
}

// LevelsPanelView is the response model of GET /api/v3/ui/model-selection/panel.
type LevelsPanelView struct {
	Levels    []LevelsPanelLevel
	Accounts  []LevelsPanelAccount
	Launches  []domain.LevelsPanelLaunch
	Handoffs  []domain.LevelsPanelHandoff
	Sessions  []domain.LevelsPanelSession
	// Choices are the owner's per-level model choices (#838); Overrides the
	// legacy rank-0 rows still read.
	Choices   []domain.LevelModelChoice
	Overrides []domain.UserLevelOverride
	Models    []LevelsPanelModel
	// NextLaunch is nil when nothing can be started.
	NextLaunch  *LevelsPanelNextLaunch
	EvaluatedAt time.Time
}

// GetLevelsPanel says what each level gives right now, with the very rule that
// arbitrates a launch (arbitrationBoard), and what it gave lately.
func (s *OrchestrationService) GetLevelsPanel(ctx context.Context, actor domain.Actor) (LevelsPanelView, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return LevelsPanelView{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"The levels panel is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	byMachine, err := s.SpawnableInstallationsByOwner(ctx, actor.UserID)
	if err != nil {
		return LevelsPanelView{}, err
	}
	machineIDs := make([]int64, 0, len(byMachine))
	for id := range byMachine {
		machineIDs = append(machineIDs, id)
	}
	sort.Slice(machineIDs, func(i, j int) bool { return machineIDs[i] < machineIDs[j] })
	var installations []domain.Installation
	for _, id := range machineIDs {
		installations = append(installations, byMachine[id]...)
	}
	board, err := s.loadArbitrationBoard(ctx, actor.UserID, installations, false)
	if err != nil {
		return LevelsPanelView{}, err
	}
	if len(installations) == 0 {
		// No tool to start: the catalog alone gives nothing.
		board.models = nil
	}

	view := LevelsPanelView{EvaluatedAt: board.now, Overrides: board.overrides, Choices: board.choices}
	for _, rank := range domain.AllLevelRanks {
		view.Levels = append(view.Levels, board.usualBoard(rank).panelLevel(rank))
	}

	view.Models = board.panelModels(installations)
	if next, _ := board.usualBoard(domain.StandardRank).pick(domain.StandardRank); next != nil {
		view.NextLaunch = &LevelsPanelNextLaunch{
			Level:    domain.LevelRoles[domain.StandardRank],
			Provider: next.Model.Account,
		}
	}

	history, err := s.repo.ListQuotaHistorySince(ctx, actor.UserID, board.now.Add(-levelsPanelSpan))
	if err != nil {
		return LevelsPanelView{}, err
	}
	view.Accounts = board.panelAccounts(history)
	if view.Launches, err = s.repo.ListRecentLaunches(ctx, actor.UserID, levelsPanelRows); err != nil {
		return LevelsPanelView{}, err
	}
	if view.Handoffs, err = s.repo.ListRecentHandoffs(ctx, actor.UserID, levelsPanelRows); err != nil {
		return LevelsPanelView{}, err
	}
	if view.Sessions, err = s.repo.ListOpenSessionModels(ctx, actor.UserID); err != nil {
		return LevelsPanelView{}, err
	}
	return view, nil
}

// usualBoard is the board the panel reads a level on: that of a launch tied to no project,
// which no supervised subscription serves by itself, unless it gives nothing. Most
// projects are closed to them: naming one would announce what rarely happens.
func (b *arbitrationBoard) usualBoard(rank int) *arbitrationBoard {
	noProject := *b
	noProject.arb = b.arb.ForProject(domain.ProjectMarks{NoProject: true}, b.toolAccounts)
	if selected, _ := noProject.pick(rank); selected == nil {
		return b
	}
	return &noProject
}

// panelLevel says what a level gives right now.
func (b *arbitrationBoard) panelLevel(rank int) LevelsPanelLevel {
	selected, reason := b.pick(rank)
	out := LevelsPanelLevel{Rank: rank}
	// A fallback is a model of another level: none of this one's candidates won.
	won := selected
	if selected != nil {
		out.Reason = reason
		chosenRank := domain.LevelOfRank(selected.Model.Rank)
		if reason != "fallback" && selected.Model.ServesRank(rank) {
			chosenRank = rank
		}
		out.Chosen = &LevelsPanelChoice{
			Tool:     selected.Model.Tool,
			Model:    selected.Model.ID,
			Effort:   selected.Model.Effort,
			Provider: selected.Model.Account,
			Rank:     chosenRank,
		}
		if reason == "fallback" {
			won = nil
		}
	}
	tiers := domain.BillingTiersOf(b.toolAccounts)
	backoffs := activeBackoffsByProvider(b.toolAccounts, b.now)
	for _, c := range b.candidates(rank, won) {
		c.Pace = roundedPace(c.Pace)
		provKey := strings.ToLower(strings.TrimSpace(c.Provider))
		tier := tiers[provKey]
		if tier == "" {
			tier = domain.BillingTierPaid
		}
		cand := LevelsPanelCandidate{
			LevelCandidate: c,
			Effort:         b.catalogEffort(c.Tool, c.ModelID),
			BillingTier:    tier,
		}
		if bk, ok := backoffs[provKey]; ok {
			t := bk.Until
			cand.RetryAt = &t
			cand.RetryAttempt = bk.N
			cand.RetryReason = bk.Reason
		}
		out.Candidates = append(out.Candidates, cand)
	}
	return out
}

func activeBackoffsByProvider(accounts []domain.ToolAccount, now time.Time) map[string]domain.AccountBackoff {
	out := make(map[string]domain.AccountBackoff)
	for _, acc := range accounts {
		bk := domain.ActiveAccountBackoff(acc.Capabilities, now)
		if bk == nil {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if prov == "" {
			continue
		}
		if prev, exists := out[prov]; !exists || bk.Until.After(prev.Until) {
			out[prov] = *bk
		}
	}
	return out
}

// catalogEffort is the reasoning effort a level candidate is started with, ""
// when the catalog sets none.
func (b *arbitrationBoard) catalogEffort(tool, levelID string) string {
	for _, m := range b.catalog {
		if strings.EqualFold(m.Tool, tool) && strings.EqualFold(m.LevelID(), levelID) {
			return m.Effort
		}
	}
	return ""
}

// panelAccounts lists the subscriptions arbitration can pick, the next one
// first, then those the human took out of it.
func (b *arbitrationBoard) panelAccounts(history []domain.QuotaWindow) []LevelsPanelAccount {
	providerOf := make(map[int64]string, len(b.toolAccounts))
	for _, acc := range b.toolAccounts {
		providerOf[acc.ID] = acc.Provider
	}
	measures := make(map[string][]domain.QuotaWindow)
	for _, q := range history {
		if prov := providerOf[q.ToolAccountID]; prov != "" {
			measures[prov] = append(measures[prov], q)
		}
	}
	arbitrable := make(map[string]bool)
	for _, m := range b.models {
		arbitrable[m.Account] = true
	}
	// The panel shows the tier arbitration orders on: the best tier of a provider,
	// not that of the first account found for it.
	tiers := domain.BillingTiersOf(b.toolAccounts)
	backoffs := activeBackoffsByProvider(b.toolAccounts, b.now)

	type ranked struct {
		LevelsPanelAccount
		place domain.LaunchPlace
	}
	var rows []ranked
	seen := make(map[string]bool)
	for _, acc := range b.toolAccounts {
		prov := acc.Provider
		if seen[prov] || b.arb.Unknown[prov] {
			continue
		}
		state := "active"
		switch {
		case b.arb.Suspended[prov]:
			state = "suspended"
		case b.arb.ManualOnly[prov]:
			state = "manual_only"
		case !arbitrable[prov]:
			continue
		}
		seen[prov] = true
		scopes := b.panelScopes(prov)
		row := ranked{
			LevelsPanelAccount: LevelsPanelAccount{
				ID:          acc.ID,
				Provider:    prov,
				Label:       acc.Label,
				State:       state,
				BillingTier: panelBillingTier(tiers, acc, prov),
				Weight:      acc.Weight,
				Filling:     shownFilling(b.accounts[prov].FillingFor(scopes)),
				Pace:        shownPace(b.accounts[prov].PaceFor(scopes)),
				History:     fillingHistory(prov, scopes, measures[prov], b.now),
			},
			place: b.arb.PlaceOf(prov, scopes, b.accounts),
		}
		row.Used, row.ResetsAt = longestWindow(b.quotasByProv[prov], scopes, b.now)
		if bk, ok := backoffs[strings.ToLower(strings.TrimSpace(prov))]; ok {
			t := bk.Until
			row.RetryAt = &t
			row.RetryAttempt = bk.N
			row.RetryReason = bk.Reason
		}
		if n := len(row.History) - 1 - int(24*time.Hour/levelsPanelStep); n >= 0 && row.History[n] != nil && row.Filling != nil {
			d := round1(*row.Filling - *row.History[n])
			row.Trend24h = &d
		}
		rows = append(rows, row)
	}

	sort.SliceStable(rows, func(i, j int) bool {
		ai, aj := rows[i].State == "active", rows[j].State == "active"
		if ai != aj {
			return ai
		}
		return rows[i].place.Compare(rows[j].place) < 0
	})
	out := make([]LevelsPanelAccount, 0, len(rows))
	for i, row := range rows {
		if row.State == "active" {
			row.Order = i + 1
		}
		out = append(out, row.LevelsPanelAccount)
	}
	return out
}

// panelBillingTier is the tier the panel shows for a provider: the best tier of
// the provider among the owner's accounts — what arbitration orders on — falling
// back to the effective tier of the shown account.
func panelBillingTier(tiers map[string]domain.BillingTier, acc domain.ToolAccount, provider string) domain.BillingTier {
	if tier, ok := tiers[strings.ToLower(strings.TrimSpace(provider))]; ok {
		return tier
	}
	return domain.EffectiveAccountBillingTier(acc)
}

// panelScopes are the quota scopes of the model that places a provider best,
// outside the reserved max level: those its line shows.
func (b *arbitrationBoard) panelScopes(provider string) []string {
	var best []string
	var bestPlace domain.LaunchPlace
	for _, m := range domain.ApplyLevelChoices(domain.ExpandLocalGridModels(b.catalog, b.toolAccounts), b.choices, b.overrides) {
		lvl := domain.LevelOfRank(m.Rank)
		if m.Account != provider || lvl == 0 || lvl == domain.MaxRank {
			continue
		}
		scopes := domain.ScopesForModel(m.Tool, m.ID, m.Account)
		if p := b.arb.PlaceOf(provider, scopes, b.accounts); best == nil || p.Compare(bestPlace) < 0 {
			best, bestPlace = scopes, p
		}
	}
	if best == nil {
		return []string{""}
	}
	return best
}

// fillingHistory replays how full a provider was over the panel's span, from its
// quota measures (oldest first): at each step, the last measure of each window, unless
// it was reset since.
func fillingHistory(provider string, scopes []string, measures []domain.QuotaWindow, now time.Time) []*float64 {
	steps := int(levelsPanelSpan / levelsPanelStep)
	out := make([]*float64, steps+1)
	type key struct{ scope, window string }
	last := make(map[key]domain.QuotaWindow)
	next := 0
	for i := range out {
		at := now.Add(-levelsPanelSpan + time.Duration(i)*levelsPanelStep)
		for next < len(measures) && !measures[next].MeasuredAt.After(at) {
			q := measures[next]
			last[key{q.Scope, q.WindowName}] = q
			next++
		}
		windows := make([]domain.QuotaWindow, 0, len(last))
		for _, q := range last {
			windows = append(windows, q)
		}
		out[i] = shownFilling(buildQuotaAccount(provider, windows, at).FillingFor(scopes))
	}
	return out
}

// longestWindow is the usage and reset of the longest quota window in scopes
// (week, else billing cycle, else any), nil once that window was reset.
func longestWindow(windows []domain.QuotaWindow, scopes []string, now time.Time) (*float64, *time.Time) {
	wanted := make(map[string]bool, len(scopes))
	for _, sc := range scopes {
		wanted[sc] = true
	}
	weight := func(w domain.QuotaWindow) int {
		switch domain.NormalizeQuotaWindow(w.WindowName) {
		case "week":
			return 2
		case "cycle":
			return 1
		}
		return 0
	}
	var best *domain.QuotaWindow
	for i := range windows {
		w := &windows[i]
		if w.Utilization == nil || !wanted[strings.ToLower(strings.TrimSpace(w.Scope))] {
			continue
		}
		if best == nil || weight(*w) > weight(*best) ||
			(weight(*w) == weight(*best) && *w.Utilization > *best.Utilization) {
			best = w
		}
	}
	if best == nil || (best.ResetsAt != nil && !best.ResetsAt.After(now)) {
		return nil, nil
	}
	return best.Utilization, best.ResetsAt
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func round2(v float64) float64 { return math.Round(v*100) / 100 }
