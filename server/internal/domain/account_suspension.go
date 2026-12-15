package domain

import (
	"fmt"
	"strings"
	"time"
)

// Account suspension (#121): the human takes a provider's subscription out of play
// until they resume it. Suspension is stronger than manual-only: the provider is never
// chosen, neither by automatic arbitration (launch, handoff, failover) nor by an
// explicit tool or model. Its open sessions are switched to another subscription as
// messages reach them (#176), unless the suspension predates that rule.
//
// Suspension holds per provider of the owner: an installation is linked to its
// provider's account without an account key from the connector, so a per-account
// switch would not be reliable. The flag is stored on every account of the provider;
// one suspended account is enough to treat the provider as suspended.

// SuspendedProviders returns the owner's suspended providers.
func SuspendedProviders(accounts []ToolAccount) map[string]bool {
	out := make(map[string]bool)
	for _, acc := range accounts {
		if acc.Suspended {
			out[strings.ToLower(strings.TrimSpace(acc.Provider))] = true
		}
	}
	return out
}

// SwitchingSuspensions returns the suspended providers whose open sessions must be
// switched elsewhere, with the date of their suspension. A suspension made before
// switching existed carries no such mark and leaves sessions where they are.
func SwitchingSuspensions(accounts []ToolAccount) map[string]time.Time {
	out := make(map[string]time.Time)
	unmarked := make(map[string]bool)
	for _, acc := range accounts {
		if !acc.Suspended {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if acc.SwitchesSessionsSince == nil {
			unmarked[prov] = true
			continue
		}
		if at, ok := out[prov]; !ok || acc.SwitchesSessionsSince.Before(at) {
			out[prov] = *acc.SwitchesSessionsSince
		}
	}
	for prov := range unmarked {
		delete(out, prov)
	}
	return out
}

// InstallationProvider is the provider an installation draws on: its linked
// account's provider, else the provider of its tool.
func InstallationProvider(inst Installation, accounts []ToolAccount) string {
	if inst.ToolAccountID != nil {
		for _, acc := range accounts {
			if acc.ID == *inst.ToolAccountID {
				return strings.ToLower(strings.TrimSpace(acc.Provider))
			}
		}
	}
	return ToolProvider(inst.Tool)
}

// ToolProvider is the provider of a tool name or alias, lower-cased ("" if unknown).
func ToolProvider(tool string) string {
	return strings.ToLower(ProviderOfTool(NormalizeToolAlias(strings.TrimSpace(tool))))
}

// ToolInstallationsProvider is the provider the installations of a tool draw on
// when they all draw on the same one (their linked account's provider, else the
// tool's). "" when no installation matches, or when they draw on several
// providers and a name alone cannot say which account a report belongs to.
func ToolInstallationsProvider(tool string, insts []Installation, accounts []ToolAccount) string {
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	provider := ""
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		prov := InstallationProvider(inst, accounts)
		if prov == "" {
			continue
		}
		if provider == "" {
			provider = prov
		} else if provider != prov {
			return ""
		}
	}
	return provider
}

// ToolInstallationsProviderOnMachine is ToolInstallationsProvider restricted
// to one machine's installations (machineID <= 0: every machine). A tool
// served by different accounts on different machines is unambiguous on each
// machine even though the owner's installations as a whole are not.
func ToolInstallationsProviderOnMachine(tool string, machineID int64, insts []Installation, accounts []ToolAccount) string {
	if machineID > 0 {
		onMachine := make([]Installation, 0, len(insts))
		for _, inst := range insts {
			if inst.MachineID == machineID {
				onMachine = append(onMachine, inst)
			}
		}
		insts = onMachine
	}
	return ToolInstallationsProvider(tool, insts, accounts)
}

// WithoutSuspendedInstallations drops installations whose accounts are all
// suspended, and filters suspended accounts out of multi-account installations,
// so that automatic selection never sees a suspended subscription.
func WithoutSuspendedInstallations(insts []Installation, accounts []ToolAccount) []Installation {
	suspended := SuspendedProviders(accounts)
	if len(suspended) == 0 {
		return insts
	}
	accProvByID := make(map[int64]string, len(accounts))
	for _, acc := range accounts {
		accProvByID[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
	}
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
		if len(inst.Accounts) > 0 {
			var kept []InstallationAccount
			for _, ia := range inst.Accounts {
				if !suspended[accProvByID[ia.ToolAccountID]] {
					kept = append(kept, ia)
				}
			}
			if len(kept) == 0 {
				continue
			}
			inst.Accounts = kept
			if suspended[InstallationProvider(inst, accounts)] {
				id := kept[0].ToolAccountID
				inst.ToolAccountID = &id
			}
			out = append(out, inst)
			continue
		}
		if suspended[InstallationProvider(inst, accounts)] {
			continue
		}
		out = append(out, inst)
	}
	return out
}

// AllKnownInstallationsSuspended reports whether insts names at least one tool
// and every installation it names is taken out by a suspended provider, so
// that no usable installation remains. With no named installation it reports
// false: nothing is known, which is not the same as everything known being
// suspended (#732).
func AllKnownInstallationsSuspended(insts []Installation, accounts []ToolAccount) bool {
	known := false
	for _, inst := range insts {
		if strings.TrimSpace(inst.Tool) != "" {
			known = true
			break
		}
	}
	if !known {
		return false
	}
	for _, inst := range WithoutSuspendedInstallations(insts, accounts) {
		if strings.TrimSpace(inst.Tool) != "" {
			return false
		}
	}
	return true
}

// SuspendedRefusal is the deterministic 409 for a launch or handoff aimed at a
// suspended provider.
func SuspendedRefusal(provider, tool string) *Refusal {
	return Conflict(
		CodeAccountSuspended,
		fmt.Sprintf("The %s subscription is suspended: Odea does not use it, even with an explicit tool or model (%s).", provider, strings.TrimSpace(tool)),
		"Resume it in Subscriptions, or pick another tool or model.",
	)
}

// CheckInstallationNotSuspended refuses an installation whose provider is suspended.
func CheckInstallationNotSuspended(inst Installation, accounts []ToolAccount) *Refusal {
	prov := InstallationProvider(inst, accounts)
	if prov != "" && SuspendedProviders(accounts)[prov] {
		return SuspendedRefusal(prov, inst.Tool)
	}
	return nil
}

// CheckToolNotSuspended refuses a tool whose provider is suspended. The tool's
// installations in insts decide (same rule as WithoutSuspendedInstallations); with
// none, the provider of the tool name itself.
func CheckToolNotSuspended(tool string, insts []Installation, accounts []ToolAccount) *Refusal {
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	if norm == "" {
		return nil
	}
	suspended := SuspendedProviders(accounts)
	if len(suspended) == 0 {
		return nil
	}
	accProvByID := make(map[int64]string, len(accounts))
	for _, acc := range accounts {
		accProvByID[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
	}
	matched := false
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		matched = true
		if len(inst.Accounts) > 0 {
			hasActive := false
			firstSuspendedProv := ""
			for _, ia := range inst.Accounts {
				prov := accProvByID[ia.ToolAccountID]
				if !suspended[prov] {
					hasActive = true
					break
				}
				if firstSuspendedProv == "" {
					firstSuspendedProv = prov
				}
			}
			if !hasActive && firstSuspendedProv != "" {
				return SuspendedRefusal(firstSuspendedProv, inst.Tool)
			}
			continue
		}
		if prov := InstallationProvider(inst, accounts); suspended[prov] {
			return SuspendedRefusal(prov, inst.Tool)
		}
	}
	if !matched {
		if prov := ToolProvider(norm); prov != "" && suspended[prov] {
			return SuspendedRefusal(prov, norm)
		}
	}
	return nil
}

// AllAccountsSuspendedRefusal is the 409 returned when every tool a machine could
// launch belongs to a suspended provider.
func AllAccountsSuspendedRefusal(machine string) *Refusal {
	return Conflict(
		CodeAccountSuspended,
		fmt.Sprintf("Every tool available on machine %q belongs to a suspended subscription.", machine),
		"Resume a subscription in Subscriptions, or launch on another machine.",
	)
}

// SessionTool is the tool a session runs, from its adapter or agent type ("" if unknown).
func SessionTool(adapter, agentType string) string {
	for _, raw := range []string{adapter, agentType} {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		if ProviderOfTool(v) != "" {
			return v
		}
		if strings.Contains(v, "claude") {
			return "claude-code"
		}
		if strings.Contains(v, "gemini") {
			return "gemini"
		}
		if strings.Contains(v, "zcode") || strings.Contains(v, "glm") {
			return "zcode"
		}
		if strings.Contains(v, "codex") {
			return "codex"
		}
		if strings.Contains(v, "cursor") {
			return "cursor-agent"
		}
	}
	return ""
}
