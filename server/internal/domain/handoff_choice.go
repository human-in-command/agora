package domain

import (
	"strings"
	"time"
)

// ChoiceOfMap reads who chose a launch's tool and model from parameters already
// decoded: Odea only when the field says so, the requester otherwise (older
// parameters carry no field).
func ChoiceOfMap(params map[string]any) string {
	if c, _ := params["choice"].(string); c == ChoiceOdea {
		return ChoiceOdea
	}
	return ChoiceRequester
}

// HandoffLaunchChoice says who chose a successor's tool and model when the
// handoff is requested: the requester as soon as it named a tool or a model, Odea
// when the level arbitration did. The same fact as for a launch, so that a first
// turn failing on the successor falls back to the next subscription.
func HandoffLaunchChoice(namesExplicitChoice bool) string {
	if namesExplicitChoice {
		return ChoiceRequester
	}
	return ChoiceOdea
}

// StoredChoiceNeedsArbitration reports whether a handoff's stored setup must be
// arbitrated again when it is replayed: it came from the arbitration, and its
// subscription has been set aside since (suspended, or paused after a refusal).
// A setup the requester imposed is kept as it is; the launch checks refuse it.
func StoredChoiceNeedsArbitration(choice, provider string, accounts []ToolAccount, now time.Time) bool {
	if choice != ChoiceOdea {
		return false
	}
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		return false
	}
	return SuspendedProviders(accounts)[prov] || QuotaPausedProviders(accounts, now)[prov]
}
