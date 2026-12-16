package domain

import (
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// Refusal codes of the data marks.
const (
	CodeClientZDRRequired apiv3.RefusalCode = "client_zdr_required"
	CodeSupervisedRefused apiv3.RefusalCode = "supervised_refused"
)

// ZDRMark says whether a subscription guarantees zero data retention, according to its
// owner. The zero value means "no": an unmarked account is never treated as ZDR.
type ZDRMark string

// The two answers an owner gives.
const (
	ZDRMarkYes ZDRMark = "yes"
	ZDRMarkNo  ZDRMark = "no"
)

// ParseZDRMark reads "yes" or "no"; anything else, including "unknown" and empty, is
// refused.
func ParseZDRMark(raw string) (ZDRMark, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes":
		return ZDRMarkYes, true
	case "no":
		return ZDRMarkNo, true
	}
	return "", false
}

// Wire is the name of the mark in the API: "yes" for an explicit ZDR mark, "no" for
// everything else (unmarked, zero value).
func (m ZDRMark) Wire() string {
	if m == ZDRMarkYes {
		return "yes"
	}
	return "no"
}

// ProjectMarks is what a project requires of the subscriptions it runs on. The zero
// value (a project without mark) requires nothing.
type ProjectMarks struct {
	Name         string
	ClientZDR    bool
	NoSupervised bool
	// NoProject: no project of the owner was found. It refuses nothing that is named, but
	// keeps the automatic choice off supervised subscriptions (Arbiter.ForProject).
	NoProject bool
}

// Marks returns what the project requires of subscriptions.
func (r ProjectIndexRepo) Marks() ProjectMarks {
	name := strings.TrimSpace(r.DisplayName)
	if name == "" {
		name = strings.TrimSpace(r.SheetTitle)
	}
	return ProjectMarks{Name: name, ClientZDR: r.ClientZDR, NoSupervised: r.NoSupervised}
}

func providerZDR(provider string, accounts []ToolAccount) bool {
	found := false
	for _, acc := range accounts {
		if provider == "" || !strings.EqualFold(strings.TrimSpace(acc.Provider), provider) {
			continue
		}
		// A free-tier account is never treated as ZDR, however it is marked:
		// free gateways do not guarantee zero data retention.
		if EffectiveAccountBillingTier(acc) == BillingTierFree {
			return false
		}
		if acc.ZDR != ZDRMarkYes {
			return false
		}
		found = true
	}
	return found
}

func providerSupervised(provider string, accounts []ToolAccount) bool {
	for _, acc := range accounts {
		if provider != "" && acc.Supervised && strings.EqualFold(strings.TrimSpace(acc.Provider), provider) {
			return true
		}
	}
	return false
}

// ForProject keeps supervised subscriptions out of the automatic choice when the work is
// for no known project: nothing says the company may see it. When the project requires
// ClientZDR, it enables fail-closed ZDR allowlist filtering via ZDRAllowedProviders.
func (a Arbiter) ForProject(p ProjectMarks, accounts []ToolAccount) Arbiter {
	if p.NoProject {
		a.Supervised = SupervisedProviders(accounts)
	}
	if p.ClientZDR {
		a.ZDROnly = true
		a.ZDRAllowed = ZDRAllowedProviders(accounts)
	}
	return a
}

// accepts reports whether the project may run on a provider of the owner.
func (p ProjectMarks) accepts(provider string, accounts []ToolAccount) bool {
	if p.ClientZDR && !providerZDR(provider, accounts) {
		return false
	}
	return !p.NoSupervised || !providerSupervised(provider, accounts)
}

func accountProvidersByID(accounts []ToolAccount) map[int64]string {
	out := make(map[int64]string, len(accounts))
	for _, acc := range accounts {
		out[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
	}
	return out
}

// InstallationsForProject drops the installations (and, on a multi-account installation,
// the bound accounts) the project may not run on, so that automatic selection never
// sees them.
func InstallationsForProject(insts []Installation, accounts []ToolAccount, p ProjectMarks) []Installation {
	if !p.ClientZDR && !p.NoSupervised {
		return insts
	}
	accProvByID := accountProvidersByID(accounts)
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
		if len(inst.Accounts) > 0 {
			var kept []InstallationAccount
			for _, ia := range inst.Accounts {
				if p.accepts(accProvByID[ia.ToolAccountID], accounts) {
					kept = append(kept, ia)
				}
			}
			if len(kept) == 0 {
				continue
			}
			inst.Accounts = kept
			if !p.accepts(InstallationProvider(inst, accounts), accounts) {
				id := kept[0].ToolAccountID
				inst.ToolAccountID = &id
			}
			out = append(out, inst)
			continue
		}
		if p.accepts(InstallationProvider(inst, accounts), accounts) {
			out = append(out, inst)
		}
	}
	return out
}

// toolProviders returns the providers the installations of a tool draw on; without any,
// the provider of the tool name itself.
func toolProviders(tool string, insts []Installation, accounts []ToolAccount) []string {
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	var out []string
	for _, inst := range insts {
		if strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			out = append(out, InstallationProvider(inst, accounts))
		}
	}
	if len(out) == 0 {
		out = append(out, ToolProvider(norm))
	}
	return out
}

func (p ProjectMarks) label() string {
	if p.Name == "" {
		return "This project"
	}
	return fmt.Sprintf("Project %q", p.Name)
}

const markZDRAdvice = "Use a subscription the owner marked as ZDR in Subscriptions, or ask the owner to mark this one if it keeps no data."

func (p ProjectMarks) refuseProviderForTool(prov, tool string, accounts []ToolAccount) *Refusal {
	if p.ClientZDR && !providerZDR(prov, accounts) {
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
			markZDRAdvice,
		)
	}
	if p.NoSupervised && providerSupervised(prov, accounts) {
		return Conflict(
			CodeSupervisedRefused,
			fmt.Sprintf("%s is set to \"No supervised subscription\", and the subscription behind %s is supervised by a company.", p.label(), tool),
			"Use a subscription that is not supervised. Only the owner changes the setting, in Projects.",
		)
	}
	return nil
}

func CheckProjectTool(p ProjectMarks, tool string, insts []Installation, accounts []ToolAccount) *Refusal {
	if strings.TrimSpace(tool) == "" || (!p.ClientZDR && !p.NoSupervised) {
		return nil
	}
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	accProvByID := accountProvidersByID(accounts)
	matched := false
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		matched = true
		if len(inst.Accounts) > 0 {
			hasZDR, hasUnsupervised, hasAccepted := p.toolAccountFlags(inst, accProvByID, accounts)
			if ref := p.toolAccountsRefusal(tool, hasZDR, hasUnsupervised, hasAccepted); ref != nil {
				return ref
			}
			continue
		}
		if ref := p.refuseProviderForTool(InstallationProvider(inst, accounts), tool, accounts); ref != nil {
			return ref
		}
	}
	if !matched {
		if ref := p.refuseProviderForTool(ToolProvider(norm), tool, accounts); ref != nil {
			return ref
		}
	}
	return nil
}

func (p ProjectMarks) toolAccountFlags(inst Installation, accProvByID map[int64]string, accounts []ToolAccount) (bool, bool, bool) {
	hasZDR, hasUnsupervised, hasAccepted := false, false, false
	for _, ia := range inst.Accounts {
		prov := accProvByID[ia.ToolAccountID]
		if providerZDR(prov, accounts) {
			hasZDR = true
		}
		if !providerSupervised(prov, accounts) {
			hasUnsupervised = true
		}
		if p.accepts(prov, accounts) {
			hasAccepted = true
		}
	}
	return hasZDR, hasUnsupervised, hasAccepted
}

func (p ProjectMarks) toolAccountsRefusal(tool string, hasZDR, hasUnsupervised, hasAccepted bool) *Refusal {
	if hasAccepted {
		return nil
	}
	if p.ClientZDR && !hasZDR {
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
			markZDRAdvice,
		)
	}
	if p.NoSupervised && !hasUnsupervised {
		return Conflict(
			CodeSupervisedRefused,
			fmt.Sprintf("%s is set to \"No supervised subscription\", and the subscription behind %s is supervised by a company.", p.label(), tool),
			"Use a subscription that is not supervised. Only the owner changes the setting, in Projects.",
		)
	}
	return Conflict(
		CodeClientZDRRequired,
		fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
		markZDRAdvice,
	)
}

// NoToolForProject is the refusal given when no tool of a machine suits the project.
func NoToolForProject(p ProjectMarks, machine string) *Refusal {
	if p.ClientZDR {
		wanted := "marked as ZDR"
		if p.NoSupervised {
			wanted += " and not supervised"
		}
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and no tool available on machine %q runs on a subscription %s.", p.label(), machine, wanted),
			"Launch on another machine, or ask the owner to mark a ZDR subscription in Subscriptions. Odea falls back to no other one.",
		)
	}
	return Conflict(
		CodeSupervisedRefused,
		fmt.Sprintf("%s is set to \"No supervised subscription\", and every tool available on machine %q runs on one supervised by a company.", p.label(), machine),
		"Launch on another machine, with a subscription that is not supervised. Only the owner changes the setting, in Projects.",
	)
}

// NoModelForProject is the refusal given when a level has no model Odea may pick for a
// client project.
func NoModelForProject(p ProjectMarks, level string) *Refusal {
	return Conflict(
		CodeClientZDRRequired,
		fmt.Sprintf("%s works for a client under zero data retention, and no subscription marked as ZDR offers Odea a model to pick for level %s.", p.label(), level),
		"Name a tool of a subscription marked as ZDR with --tool and one of its ZDR models with --model, or ask for another level. Odea falls back to no other subscription.",
	)
}

// NoCreditForProject is the refusal given when the subscriptions a client project may run
// on are out of credit: the work waits.
func NoCreditForProject(p ProjectMarks, provider string, w QuotaWindow) *Refusal {
	wait := "Wait for its credit to come back"
	if w.ResetsAt != nil {
		wait = "Wait for its reset at " + w.ResetsAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return Conflict(
		CodeClientZDRRequired,
		fmt.Sprintf("%s works for a client under zero data retention, and the ZDR subscription it runs on (%s) has no credit left. Odea does not fall back to another one.", p.label(), provider),
		wait+", or ask the owner to mark another subscription as ZDR in Subscriptions.",
	)
}

// ClientZDRWaits completes the alert of a session out of credit on a client project.
const ClientZDRWaits = "Its project works for a client under zero data retention: Odea moves it to no subscription that is not marked as ZDR. Wait for the credit, or mark another subscription as ZDR in Subscriptions."

// -- models a tool declares as not ZDR ---------------------------------------
