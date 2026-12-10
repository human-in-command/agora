package domain

import (
	"strings"

	"agora/shared/apiv3"
)

// How launches are shared between subscriptions: the least full one is picked, each
// filling being divided by the weight its owner gave the subscription.

// NearlyFull is the filling from which a subscription comes after the others, whatever
// its weight.
const NearlyFull = 90.0

// LaunchWeight is how often its owner wants a subscription picked against the others.
type LaunchWeight string

const (
	WeightLess   LaunchWeight = "less"
	WeightNormal LaunchWeight = "normal"
	WeightMore   LaunchWeight = "more"
)

// Factor is what the filling of the subscription is divided by.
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
	matched := a.matchedScopes(applicable)
	if len(matched) == 0 {
		return a.Filling()
	}
	best, known := 0.0, false
	for _, sub := range matched {
		if f, ok := sub.Filling(); ok && (!known || f > best) {
			best, known = f, true
		}
	}
	return best, known
}

// LaunchPlace is the place of a subscription in the automatic choice.
type LaunchPlace struct {
	tier  int
	share float64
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
	case p.share < o.share:
		return -1
	case p.share > o.share:
		return 1
	}
	return 0
}

// PlaceOf is the place of a provider, for a model drawing on these quota scopes.
func (a Arbiter) PlaceOf(provider string, scopes []string, accounts map[string]QuotaAccount) LaunchPlace {
	filling, known := accounts[provider].FillingFor(scopes)
	place := LaunchPlace{tier: tierRoom, share: filling / a.Weights[provider].Factor()}
	switch {
	case !known:
		place.tier = tierUnread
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
