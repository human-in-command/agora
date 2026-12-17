package domain

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Pure usage-window sizing, provider attribution, and estimated quota-share
// calculation from quota_history deltas and weighted token consumption.

const (
	// MaxCustomUsageSpan caps arbitrary from/to queries to one year.
	MaxCustomUsageSpan = 365 * 24 * time.Hour
	// MinCustomUsageSpan keeps custom windows at least 15 minutes wide.
	MinCustomUsageSpan = 15 * time.Minute
	maxCustomUsageBars = 96
)

var customUsageSteps = []time.Duration{
	time.Minute,
	2 * time.Minute,
	5 * time.Minute,
	10 * time.Minute,
	15 * time.Minute,
	30 * time.Minute,
	time.Hour,
	2 * time.Hour,
	4 * time.Hour,
	6 * time.Hour,
	12 * time.Hour,
	24 * time.Hour,
	48 * time.Hour,
	72 * time.Hour,
	7 * 24 * time.Hour,
}

// BuildCustomUsageWindow returns a UsageWindow sized for an explicit [from, to]
// range with a clean step keeping the bar count bounded (<= 96).
func BuildCustomUsageWindow(name string, from, to time.Time) UsageWindow {
	if strings.TrimSpace(name) == "" {
		name = "custom"
	}
	span := to.Sub(from)
	if span < MinCustomUsageSpan {
		span = MinCustomUsageSpan
	}
	if span > MaxCustomUsageSpan {
		span = MaxCustomUsageSpan
	}
	step := customUsageSteps[len(customUsageSteps)-1]
	for _, candidate := range customUsageSteps {
		if int(math.Ceil(float64(span)/float64(candidate))) <= maxCustomUsageBars {
			step = candidate
			break
		}
	}
	bars := int(math.Ceil(float64(span) / float64(step)))
	if bars < 1 {
		bars = 1
	}
	return UsageWindow{
		Name: name,
		Span: time.Duration(bars) * step,
		Step: step,
	}
}

// BuildAllUsageWindow constructs the "all" window spanning from the oldest
// recorded activity minute up to now (falling back to 7d when no history exists).
func BuildAllUsageWindow(oldest *time.Time, now time.Time) (time.Time, UsageWindow) {
	nowUTC := now.UTC().Truncate(time.Minute).Add(time.Minute)
	if oldest == nil || oldest.IsZero() || !oldest.Before(nowUTC) {
		win := ParseUsageWindow("7d")
		win.Name = "all"
		return nowUTC.Add(-win.Span), win
	}
	since := oldest.UTC().Truncate(time.Minute)
	if nowUTC.Sub(since) > MaxCustomUsageSpan {
		since = nowUTC.Add(-MaxCustomUsageSpan)
	}
	win := BuildCustomUsageWindow("all", since, nowUTC)
	return since, win
}

// QuotaHistorySample is one chronological utilization reading for a tool account.
type QuotaHistorySample struct {
	ToolAccountID int64
	Provider      string
	Scope         string
	Window        string
	Utilization   float64
	ResetsAt      *time.Time
	MeasuredAt    time.Time
}

// AccountQuotaDelta summarizes the positive observed quota increase for one
// measured account over a usage query window.
type AccountQuotaDelta struct {
	AccountID      int64   `json:"account_id"`
	Provider       string  `json:"provider"`
	Scope          string  `json:"scope,omitempty"`
	Window         string  `json:"window"`
	DeltaPct       float64 `json:"delta_pct"`
	UncertaintyPct int     `json:"uncertainty_pct"`
	WeightedTotal  float64 `json:"weighted_total,omitempty"`
}

// SessionWeightInput provides the counters needed to weight a session's share
// of its account's observed quota delta.
type SessionWeightInput struct {
	SessionID     int64
	ToolAccountID *int64
	Provider      string
	Model         string
	Level         string
	Input         int64
	Output        int64
	CacheRead     int64
	CacheWrite    int64
}

// PrimaryQuotaWindowForProvider returns the primary stable quota window, optional
// primary scope filter, and honest uncertainty estimate (%) for a provider.
// Unmeasured providers (e.g. opencode, xai, mistral, local) return measurable=false.
func PrimaryQuotaWindowForProvider(provider string) (window, primaryScope string, uncertaintyPct int, measurable bool) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "zai":
		return "week", "", 15, true
	case "google":
		return "week", "gemini", 20, true
	case "anthropic":
		return "week", "", 20, true
	case "cursor":
		return "cycle", "", 25, true
	case "openai":
		return "month", "", 30, true
	case "openrouter":
		return "day", "", 25, true
	default:
		return "", "", 0, false
	}
}

// ComputePositiveQuotaDelta accumulates positive utilization increments across
// chronologically ordered samples of a single (account, scope, window) series,
// ignoring downward resets while preserving consumption after a window rollover.
func ComputePositiveQuotaDelta(samples []QuotaHistorySample) float64 {
	if len(samples) < 2 {
		return 0
	}
	ordered := make([]QuotaHistorySample, len(samples))
	copy(ordered, samples)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].MeasuredAt.Before(ordered[j].MeasuredAt)
	})

	var delta float64
	prev := ordered[0]
	for _, cur := range ordered[1:] {
		resetRolled := false
		if prev.ResetsAt != nil && cur.ResetsAt != nil && cur.ResetsAt.Sub(*prev.ResetsAt) > 5*time.Minute {
			resetRolled = true
		}
		if resetRolled {
			if cur.Utilization > 0 && cur.Utilization < prev.Utilization {
				delta += cur.Utilization
			} else if cur.Utilization > prev.Utilization {
				delta += cur.Utilization - prev.Utilization
			}
		} else if cur.Utilization > prev.Utilization {
			delta += cur.Utilization - prev.Utilization
		}
		prev = cur
	}
	return round2(delta)
}

// ComputeAccountQuotaDeltas filters raw quota_history samples to each measured
// provider's primary window (excluding secondary pools like Google Claude/GPT)
// and computes positive cumulative quota deltas keyed by tool_account_id.
func ComputeAccountQuotaDeltas(samples []QuotaHistorySample) map[int64]AccountQuotaDelta {
	type seriesKey struct {
		accountID int64
		scope     string
	}
	grouped := make(map[seriesKey][]QuotaHistorySample)
	meta := make(map[int64]AccountQuotaDelta)

	for _, s := range samples {
		prov := strings.ToLower(strings.TrimSpace(s.Provider))
		wantWin, wantScope, uncertainty, ok := PrimaryQuotaWindowForProvider(prov)
		if !ok {
			continue
		}
		normWin := NormalizeQuotaWindow(s.Window)
		if normWin != wantWin {
			continue
		}
		normScope := strings.ToLower(strings.TrimSpace(s.Scope))
		if wantScope != "" && normScope != "" && !strings.Contains(normScope, wantScope) {
			continue
		}
		k := seriesKey{accountID: s.ToolAccountID, scope: normScope}
		grouped[k] = append(grouped[k], s)
		if _, exists := meta[s.ToolAccountID]; !exists {
			meta[s.ToolAccountID] = AccountQuotaDelta{
				AccountID:      s.ToolAccountID,
				Provider:       prov,
				Scope:          normScope,
				Window:         wantWin,
				UncertaintyPct: uncertainty,
			}
		}
	}

	out := make(map[int64]AccountQuotaDelta, len(meta))
	for k, series := range grouped {
		d := ComputePositiveQuotaDelta(series)
		entry := meta[k.accountID]
		// Prefer the scope with the largest observed delta (or exact primary scope).
		prev, exists := out[k.accountID]
		if !exists || d > prev.DeltaPct {
			entry.Scope = k.scope
			entry.DeltaPct = d
			out[k.accountID] = entry
		}
	}
	return out
}

// SessionQuotaWeight estimates a session's relative quota consumption weight
// without letting high cache_read volume dominate fresh input/output tokens.
func SessionQuotaWeight(in SessionWeightInput) float64 {
	raw := float64(in.Input)*1.0 +
		float64(in.CacheWrite)*1.25 +
		float64(in.CacheRead)*0.10 +
		float64(in.Output)*5.0
	if raw <= 0 {
		return 0
	}
	return raw * modelTierWeightMultiplier(in.Level, in.Model)
}

func modelTierWeightMultiplier(level, model string) float64 {
	lvl := strings.ToLower(strings.TrimSpace(level))
	switch lvl {
	case "max", "ultimate", "expert":
		return 2.0
	case "advanced":
		return 1.3
	case "basic":
		return 0.6
	case "standard":
		return 1.0
	}
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "xhigh"), strings.Contains(m, "opus"), strings.Contains(m, "-max"):
		return 2.0
	case strings.Contains(m, "high"), strings.Contains(m, "sonnet"):
		return 1.3
	case strings.Contains(m, "hydrogen"), strings.Contains(m, "haiku"), strings.Contains(m, "mini"), strings.Contains(m, "flash"):
		return 0.6
	default:
		return 1.0
	}
}

// AttributeSessionQuotaShares distributes each account's observed positive quota
// delta proportionally across sessions weighted by SessionQuotaWeight.
// Returns per-session estimated quota share (%) and provider-keyed delta metadata.
func AttributeSessionQuotaShares(
	deltas map[int64]AccountQuotaDelta,
	sessions []SessionWeightInput,
) (map[int64]float64, map[string]AccountQuotaDelta) {
	shares := make(map[int64]float64)
	byProvider := make(map[string]AccountQuotaDelta)
	if len(deltas) == 0 {
		return shares, byProvider
	}

	uniqueProvAcc := buildUniqueProviderAccountMap(deltas)
	matchedAcc := make(map[int64]int64, len(sessions))
	weights := make(map[int64]float64, len(sessions))
	sumByAcc := make(map[int64]float64, len(deltas))

	for _, s := range sessions {
		w := SessionQuotaWeight(s)
		accID := resolveSessionDeltaAccount(s, deltas, uniqueProvAcc)
		if w <= 0 || accID == 0 {
			continue
		}
		matchedAcc[s.SessionID] = accID
		weights[s.SessionID] = w
		sumByAcc[accID] += w
	}

	for sid, accID := range matchedAcc {
		if d, totalW := deltas[accID], sumByAcc[accID]; d.DeltaPct > 0 && totalW > 0 {
			shares[sid] = round2(d.DeltaPct * weights[sid] / totalW)
		}
	}
	return shares, groupDeltasByProvider(deltas, sumByAcc)
}

func buildUniqueProviderAccountMap(deltas map[int64]AccountQuotaDelta) map[string]int64 {
	counts := make(map[string]int, len(deltas))
	first := make(map[string]int64, len(deltas))
	for id, d := range deltas {
		if prov := strings.ToLower(strings.TrimSpace(d.Provider)); prov != "" {
			counts[prov]++
			first[prov] = id
		}
	}
	unique := make(map[string]int64, len(first))
	for prov, id := range first {
		if counts[prov] == 1 {
			unique[prov] = id
		}
	}
	return unique
}

func resolveSessionDeltaAccount(
	s SessionWeightInput,
	deltas map[int64]AccountQuotaDelta,
	uniqueProvAcc map[string]int64,
) int64 {
	if s.ToolAccountID != nil && *s.ToolAccountID > 0 {
		if _, ok := deltas[*s.ToolAccountID]; ok {
			return *s.ToolAccountID
		}
	}
	return uniqueProvAcc[strings.ToLower(strings.TrimSpace(s.Provider))]
}

func groupDeltasByProvider(deltas map[int64]AccountQuotaDelta, sumByAcc map[int64]float64) map[string]AccountQuotaDelta {
	byProvider := make(map[string]AccountQuotaDelta, len(deltas))
	for id, d := range deltas {
		prov := strings.ToLower(strings.TrimSpace(d.Provider))
		if prov == "" {
			continue
		}
		d.WeightedTotal = round2(sumByAcc[id])
		if prev, exists := byProvider[prov]; !exists || d.DeltaPct > prev.DeltaPct {
			byProvider[prov] = d
		}
	}
	return byProvider
}

// multiProviderTool reports whether a tool's sessions may carry a model of any
// provider: one of the known remote providers by prefix, or a local endpoint's
// id as prefix (e.g. ep0/qwen4-35b-a3b on a local subscription).
func multiProviderTool(tool string) bool {
	switch NormalizeToolAlias(tool) {
	case "opencode", "pi", "dsh":
		return true
	}
	return false
}

// ResolveUsageSessionProvider determines which provider a usage session draws on,
// preferring the bound tool account provider (distinguishing opencode, openrouter,
// kilo, requesty and local providers) before falling back to model prefixes and tool defaults.
func ResolveUsageSessionProvider(accountProvider, model, agentType, adapter string) string {
	if p := strings.ToLower(strings.TrimSpace(accountProvider)); p != "" {
		return p
	}
	m := strings.ToLower(strings.TrimSpace(model))
	if multiProviderTool(adapter) || multiProviderTool(agentType) {
		if prefix, _, hasSlash := strings.Cut(m, "/"); hasSlash {
			switch prefix {
			case "opencode":
				return "opencode"
			case "openrouter":
				return "openrouter"
			case "kilo":
				return "kilo"
			case "requesty":
				return "requesty"
			default:
				// any other prefix is a local endpoint's id, not a provider name
				return "local"
			}
		}
		// a bare id: the tool's own default decides, as before
	}
	if p := ProviderOfTool(agentType); p != "" {
		return p
	}
	return ProviderOfTool(adapter)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
