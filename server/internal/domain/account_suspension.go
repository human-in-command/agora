package domain

import (
	"fmt"
	"strings"
)

// Account suspension (#121): the human takes a provider's subscription out of play
// until they resume it. Suspension is stronger than manual-only: the provider is never
// chosen, neither by automatic arbitration (launch, handoff, failover) nor by an
// explicit tool or model. Running sessions are left untouched.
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

// WithoutSuspendedInstallations drops the installations of a suspended provider, so
// that automatic selection never sees them.
func WithoutSuspendedInstallations(insts []Installation, accounts []ToolAccount) []Installation {
	suspended := SuspendedProviders(accounts)
	if len(suspended) == 0 {
		return insts
	}
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
		if suspended[InstallationProvider(inst, accounts)] {
			continue
		}
		out = append(out, inst)
	}
	return out
}

// SuspendedRefusal is the deterministic 409 for a launch or handoff aimed at a
// suspended provider.
func SuspendedRefusal(provider, tool string) *Refusal {
	return Conflict(
		CodeAccountSuspended,
		fmt.Sprintf("The %s subscription is suspended: Agora does not use it, even with an explicit tool or model (%s).", provider, strings.TrimSpace(tool)),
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
	matched := false
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		matched = true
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
