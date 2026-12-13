package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Agora spreads launches by how full each subscription is: one whose filling it does not
// know how to read is never picked by itself. It runs when someone names its tool or its
// model. A reading that is only missing for now (new installation, connector restarted,
// expired login) takes nothing out: a read failure must not stop the launches.

// readProviders are those whose filling a connector knows how to read.
var readProviders = map[string]bool{
	"anthropic":  true,
	"google":     true,
	"zai":        true,
	"cursor":     true,
	"openrouter": true,
}

// FillingKnown reports whether Agora knows how to read how full an account is: its
// provider is read, its connector declares that it reads it, or a reading came. A window
// read as full says nothing once it was reset: some tools only report the wall.
func FillingKnown(acc ToolAccount, windows []QuotaWindow, now time.Time) bool {
	if acc.Type != "api" && readProviders[strings.ToLower(strings.TrimSpace(acc.Provider))] {
		return true
	}
	if declaresQuotaReading(acc.Capabilities) {
		return true
	}
	for _, w := range windows {
		if w.ToolAccountID != acc.ID || w.Utilization == nil {
			continue
		}
		if *w.Utilization < 100 || w.ResetsAt == nil || now.Before(*w.ResetsAt) {
			return true
		}
	}
	return false
}

func declaresQuotaReading(capabilities []byte) bool {
	const reading = "agora/account.quota.read"
	var doc struct {
		Present   map[string]json.RawMessage `json:"present"`
		Presentes map[string]json.RawMessage `json:"presentes"`
	}
	if len(capabilities) == 0 || json.Unmarshal(capabilities, &doc) != nil {
		return false
	}
	_, present := doc.Present[reading]
	_, presentes := doc.Presentes[reading]
	return present || presentes
}

// UnknownFillings marks the providers whose filling is unknown. The only subscription of
// its owner is left out, since there is nothing to choose; not a pay-per-use account,
// which is never spent by surprise. So is everything before any account is declared.
func UnknownFillings(accounts []ToolAccount, quotas []QuotaWindow, now time.Time) map[string]bool {
	out := make(map[string]bool)
	if len(accounts) == 0 {
		return out
	}
	for _, prov := range providerOfTool {
		out[prov] = !readProviders[prov]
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
		tier := NormalizeBillingTier(acc.BillingTier, acc.Type)
		if tier == BillingTierLocal ||
			(tier == BillingTierFree && acc.AutoPick) ||
			FillingKnown(acc, quotas, now) ||
			(len(owned) == 1 && !perUse) {
			delete(out, prov)
		}
	}
	return out
}

// FirstPickable is the installation taken when no model of the level can be: the first one
// Agora may pick by itself, a ZDR tool first when one is required; -1 for none. keptOut
// lists the providers only a named tool takes.
func FirstPickable(insts []Installation, accounts []ToolAccount, keptOut map[string]bool, zdrRequired bool) int {
	first := -1
	for i, inst := range insts {
		if keptOut[InstallationProvider(inst, accounts)] {
			continue
		}
		if !zdrRequired || InstallationGuaranteesZDR(inst, accounts) {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// NothingPickable refuses a launch that names no tool, where Agora may pick none.
func NothingPickable(machine string) *Refusal {
	return InvalidInput(
		apiv3.CodeInvalidField,
		fmt.Sprintf("Agora picks none of the subscriptions usable on machine %q by itself: it cannot read how full they are, or a company supervises them and the launch is for no known project.", machine),
		"Name the tool to use ('tool').",
		apiv3.FieldProblem{Name: "tool", Problem: "required"},
	)
}
