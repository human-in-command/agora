package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Agora spreads launches by how full each subscription is: one whose filling it cannot
// read is never picked by itself. It runs when someone names its tool or its model.

// FillingKnown reports whether the readings of a subscription say how full it is. A
// window read as full says nothing once it was reset: some tools only report the wall.
func FillingKnown(windows []QuotaWindow, now time.Time) bool {
	for _, w := range windows {
		if w.Utilization == nil {
			continue
		}
		if *w.Utilization < 100 || w.ResetsAt == nil || now.Before(*w.ResetsAt) {
			return true
		}
	}
	return false
}

// UnknownFillings lists the providers whose filling is unknown. The only subscription of
// its owner is left out, since there is nothing to choose; not a pay-per-use account,
// which is never spent by surprise. So is everything before any account is declared.
func UnknownFillings(accounts []ToolAccount, quotas []QuotaWindow, now time.Time) map[string]bool {
	out := make(map[string]bool)
	if len(accounts) == 0 {
		return out
	}
	for _, prov := range providerOfTool {
		out[prov] = true
	}
	byAccount := make(map[int64][]QuotaWindow)
	for _, w := range quotas {
		byAccount[w.ToolAccountID] = append(byAccount[w.ToolAccountID], w)
	}
	perUse := false
	owned := make(map[string]bool)
	for _, acc := range accounts {
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		owned[prov] = true
		out[prov] = true
		perUse = perUse || acc.Type == "api"
	}
	for _, acc := range accounts {
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if FillingKnown(byAccount[acc.ID], now) || (len(owned) == 1 && !perUse) {
			delete(out, prov)
		}
	}
	return out
}

// FirstPickable is the installation taken when no model of the level can be: the first one
// Agora may pick by itself, a ZDR tool first when one is required; -1 for none.
func FirstPickable(insts []Installation, accounts []ToolAccount, unknown map[string]bool, zdrRequired bool) int {
	first := -1
	for i, inst := range insts {
		if unknown[InstallationProvider(inst, accounts)] {
			continue
		}
		if !zdrRequired || ToolGuaranteesZDR(inst.Tool) {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// NoKnownFilling refuses a launch that names no tool, where Agora may pick none.
func NoKnownFilling(machine string) *Refusal {
	return InvalidInput(
		apiv3.CodeInvalidField,
		fmt.Sprintf("Agora cannot read how full any subscription usable on machine %q is, so it picks none by itself.", machine),
		"Name the tool to use ('tool').",
		apiv3.FieldProblem{Name: "tool", Problem: "required"},
	)
}
