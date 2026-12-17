package domain

import (
	"math"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// How launches are shared between subscriptions: the one with the most credit to spend
// before its reset (highest pace) is picked, each pace being multiplied by the weight
// its owner gave the subscription.

// NearlyFull is the filling from which a subscription comes after the others, whatever
// its weight.
const NearlyFull = 90.0

// minPaceTimeLeft is the floor on remaining time before a reset so pace stays finite
// in the last hour of a window.
const minPaceTimeLeft = time.Hour

// LaunchWeight is how often its owner wants a subscription picked against the others.
type LaunchWeight string

const (
	WeightLess   LaunchWeight = "less"
	WeightNormal LaunchWeight = "normal"
	WeightMore   LaunchWeight = "more"
)

// Factor is what the pace of the subscription is multiplied by.
func (w LaunchWeight) Factor() float64 {
	switch w {
	case WeightLess:
		return 0.5
	case WeightMore:
		return 2
	default:
		return 1
	}
}

// ParseLaunchWeight reads a weight sent by the interface.
func ParseLaunchWeight(raw string) (LaunchWeight, *Refusal) {
	switch w := LaunchWeight(strings.TrimSpace(raw)); w {
	case WeightLess, WeightNormal, WeightMore:
		return w, nil
	}
	return "", InvalidInput(
		apiv3.CodeInvalidField,
		"weight must be less, normal or more.",
		`Send {"weight": "less"}, {"weight": "normal"} or {"weight": "more"}.`,
		apiv3.FieldProblem{Name: "weight", Problem: "must be less, normal or more"},
	)
}

// LaunchWeights is the weight of each provider.
func LaunchWeights(accounts []ToolAccount) map[string]LaunchWeight {
	out := make(map[string]LaunchWeight, len(accounts))
	for _, acc := range accounts {
		out[strings.ToLower(strings.TrimSpace(acc.Provider))] = acc.Weight
	}
	return out
}

// ProviderLastLaunch is the date of the last launch on one provider, read from
// the launches already recorded.
type ProviderLastLaunch struct {
	Provider string
	At       time.Time
}

// LastLaunchByProvider maps each provider to the date of its last launch, so free
// subscriptions without a reading take turns between launches (#970).
func LastLaunchByProvider(launches []ProviderLastLaunch) map[string]time.Time {
	out := make(map[string]time.Time, len(launches))
	for _, l := range launches {
		prov := strings.ToLower(strings.TrimSpace(l.Provider))
		if prov == "" {
			continue
		}
		if at, ok := out[prov]; !ok || l.At.After(at) {
			out[prov] = l.At
		}
	}
	return out
}

// Filling is how full an account is: its fullest window that was not reset since it was
// read. A reading holds until then, however old. The second result is false without one.
func (a QuotaAccount) Filling() (float64, bool) {
	best, known := 0.0, false
	keep := func(f float64) {
		if !known || f > best {
			best, known = f, true
		}
	}
	if len(a.Scopes) > 0 && len(a.Quotas) == 0 {
		for _, sub := range a.Scopes {
			if f, ok := sub.Filling(); ok {
				keep(f)
			}
		}
		return best, known
	}
	for _, f := range a.ValidQuotas() {
		keep(f)
	}
	return best, known
}

// FillingFor is Filling over the quota scopes that apply to a model.
func (a QuotaAccount) FillingFor(applicable []string) (float64, bool) {
	if len(a.Scopes) == 0 {
		return a.Filling()
	}
	best, known := 0.0, false
	for _, sub := range a.matchedScopes(applicable) {
		if f, ok := sub.Filling(); ok && (!known || f > best) {
			best, known = f, true
		}
	}
	return best, known
}

// windowPaceRank orders quota windows from shortest to longest so a subscription's
// pace comes from its longest applicable window (month/cycle > week > day > 5h).
func windowPaceRank(name string) int {
	switch strings.ToLower(NormalizeQuotaWindow(name)) {
	case "cycle", "month":
		return 4
	case "week":
		return 3
	case "day":
		return 2
	case "5h":
		return 1
	default:
		return 0
	}
}

// windowLength returns the duration of a quota window ending at resetsAt, or 0 when
// the window name has no known length or needs resetsAt.
func windowLength(name string, resetsAt *time.Time) time.Duration {
	switch strings.ToLower(NormalizeQuotaWindow(name)) {
	case "5h":
		return 5 * time.Hour
	case "day":
		return 24 * time.Hour
	case "week":
		return 7 * 24 * time.Hour
	case "cycle", "month":
		if resetsAt == nil {
			return 0
		}
		return calendarMonthLength(*resetsAt)
	default:
		return 0
	}
}

// calendarMonthLength is the duration between resetsAt and the same day of the previous
// month (clamped to the previous month's last day when shorter).
func calendarMonthLength(resetsAt time.Time) time.Duration {
	y, m, d := resetsAt.Date()
	pm := m - 1
	py := y
	if pm < time.January {
		pm = time.December
		py--
	}
	lastDay := time.Date(y, m, 0, 0, 0, 0, 0, resetsAt.Location()).Day()
	if d > lastDay {
		d = lastDay
	}
	prev := time.Date(py, pm, d, resetsAt.Hour(), resetsAt.Minute(), resetsAt.Second(), resetsAt.Nanosecond(), resetsAt.Location())
	return resetsAt.Sub(prev)
}

// windowPace computes how much credit a single valid window has left to spend relative
// to the fraction of its window still ahead: 1 is on pace, >1 has credit to spend
// before reset, <1 is going too fast.
func windowPace(name string, used float64, resetsAt *time.Time, now time.Time) float64 {
	left := (100.0 - math.Min(used, 100.0)) / 100.0
	if left < 0 {
		left = 0
	}
	length := windowLength(name, resetsAt)
	timeLeft := 1.0
	if length > 0 && resetsAt != nil && !now.IsZero() {
		raw := resetsAt.Sub(now).Seconds() / length.Seconds()
		minFrac := minPaceTimeLeft.Seconds() / length.Seconds()
		if minFrac > 1 {
			minFrac = 1
		}
		if raw < minFrac {
			timeLeft = minFrac
		} else if raw < 1 {
			timeLeft = raw
		}
	}
	return left / timeLeft
}

// longestWindowPace returns the pace of the longest valid window in a (the smallest
// pace if several valid windows share the same longest length), together with that
// window's rank.
func (a QuotaAccount) longestWindowPace() (pace float64, rank int, known bool) {
	keep := func(p float64, r int) {
		if !known || r > rank || (r == rank && p < pace) {
			pace, rank, known = p, r, true
		}
	}
	if len(a.Scopes) > 0 && len(a.Quotas) == 0 {
		for _, sub := range a.Scopes {
			if p, r, ok := sub.longestWindowPace(); ok {
				keep(p, r)
			}
		}
		return pace, rank, known
	}
	for win, used := range a.ValidQuotas() {
		var reset *time.Time
		if a.Resets != nil {
			reset = a.Resets[win]
		}
		keep(windowPace(win, used, reset, a.Now), windowPaceRank(win))
	}
	return pace, rank, known
}

// Pace is the pace of an account's longest valid window. The second result is false
// without a valid reading.
func (a QuotaAccount) Pace() (float64, bool) {
	p, _, ok := a.longestWindowPace()
	return p, ok
}

// PaceFor is Pace over the quota scopes that apply to a model.
func (a QuotaAccount) PaceFor(applicable []string) (float64, bool) {
	if len(a.Scopes) == 0 {
		return a.Pace()
	}
	best, bestRank, known := 0.0, -1, false
	for _, sub := range a.matchedScopes(applicable) {
		if p, r, ok := sub.longestWindowPace(); ok && (!known || r > bestRank || (r == bestRank && p < best)) {
			best, bestRank, known = p, r, true
		}
	}
	return best, known
}

// LaunchPlace is the place of a subscription in the automatic choice.
type LaunchPlace struct {
	tier  int
	score float64
}

const (
	tierRoom = iota
	tierUnread
	tierNearlyFull
	tierFull
)

// Compare is negative when p is picked before o.
func (p LaunchPlace) Compare(o LaunchPlace) int {
	switch {
	case p.tier != o.tier:
		return p.tier - o.tier
	case p.score > o.score:
		return -1
	case p.score < o.score:
		return 1
	}
	return 0
}

// PlaceOf is the place of a provider, for a model drawing on these quota scopes.
func (a Arbiter) PlaceOf(provider string, scopes []string, accounts map[string]QuotaAccount) LaunchPlace {
	acc := accounts[provider]
	filling, known := acc.FillingFor(scopes)
	if !known {
		return LaunchPlace{tier: tierUnread}
	}
	pace, _ := acc.PaceFor(scopes)
	place := LaunchPlace{tier: tierRoom, score: pace * a.Weights[provider].Factor()}
	switch {
	case filling >= SaturationThreshold:
		place.tier = tierFull
	case filling >= NearlyFull:
		place.tier = tierNearlyFull
	}
	return place
}

func (a Arbiter) placeOfModel(m AvailableModel, accounts map[string]QuotaAccount) LaunchPlace {
	return a.PlaceOf(m.Account, a.scopesOf(m), accounts)
}

// fillingOfModel is nil without a reading.
func (a Arbiter) fillingOfModel(m AvailableModel, accounts map[string]QuotaAccount) *float64 {
	f, known := accounts[m.Account].FillingFor(a.scopesOf(m))
	if !known {
		return nil
	}
	return &f
}

// paceOfModel is nil without a reading.
func (a Arbiter) paceOfModel(m AvailableModel, accounts map[string]QuotaAccount) *float64 {
	p, known := accounts[m.Account].PaceFor(a.scopesOf(m))
	if !known {
		return nil
	}
	return &p
}
