package domain

import "strings"

// Which tool carries a launch, once the subscription and the model are chosen: several
// tools can use the same subscription with the same model.

// defaultToolOrder is the order of the tools that can use any subscription, the lightest
// first. It applies when the subscription names no preferred tool.
var defaultToolOrder = []string{"pi", "opencode", "dsh"}

// PreferredToolsOf is the tool the owner set on each subscription, by provider.
func PreferredToolsOf(accounts []ToolAccount) map[string]string {
	out := make(map[string]string)
	for _, acc := range accounts {
		if tool := canonicalTool(acc.PreferredTool); tool != "" {
			out[canonicalProvider(acc.Provider)] = tool
		}
	}
	return out
}

func canonicalTool(tool string) string { return strings.ToLower(NormalizeToolAlias(tool)) }

func canonicalProvider(provider string) string { return strings.ToLower(strings.TrimSpace(provider)) }

// toolPlace orders the tools of one subscription: its preferred tool, its native tool,
// the default order, then any other tool.
func (a Arbiter) toolPlace(m AvailableModel) int {
	tool := canonicalTool(m.Tool)
	if tool == a.PreferredTools[canonicalProvider(m.Account)] {
		return 0
	}
	if IsNativeProvider(m.Tool, m.Account) {
		return 1
	}
	for i, name := range defaultToolOrder {
		if tool == name {
			return 2 + i
		}
	}
	return 2 + len(defaultToolOrder)
}

// withBestTool returns the chosen model under the tool that should carry it, among the
// candidates of the same subscription and model. The order of the candidates settles a tie.
func (a Arbiter) withBestTool(chosen AvailableModel, candidates []AvailableModel, accounts map[string]QuotaAccount) AvailableModel {
	best, place := chosen, a.toolPlace(chosen)
	for _, m := range candidates {
		if !sameOffer(m, chosen) || a.isSaturatedModel(m, accounts) != a.isSaturatedModel(chosen, accounts) {
			continue
		}
		if p := a.toolPlace(m); p < place {
			best, place = m, p
		}
	}
	return best
}

// sameOffer reports whether two entries are the same model of the same subscription, with
// the same effort and level, whatever the tool.
func sameOffer(x, y AvailableModel) bool {
	return canonicalProvider(x.Account) == canonicalProvider(y.Account) && x.Rank == y.Rank && x.Effort == y.Effort &&
		strings.EqualFold(BareModelID(x.ID), BareModelID(y.ID))
}
