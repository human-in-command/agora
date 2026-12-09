package domain

import (
	"fmt"
	"strings"
)

// Account suspension (#121): the human takes an account out of play until they
// resume it. A suspended account is stronger than manual-only: it is never chosen,
// neither by automatic arbitration (launch, handoff, failover) nor by an explicit
// tool or model. Running sessions are left untouched.

// SuspendedAccountIDs indexes the suspended accounts by id.
func SuspendedAccountIDs(accounts []ToolAccount) map[int64]ToolAccount {
	out := make(map[int64]ToolAccount)
	for _, acc := range accounts {
		if acc.Suspended {
			out[acc.ID] = acc
		}
	}
	return out
}

// SuspendedProviders returns the providers whose every account is suspended. The
// arbiter reasons per provider: a provider that still has one account in play stays
// a candidate, and its suspended accounts are removed at the installation level by
// WithoutSuspendedInstallations.
func SuspendedProviders(accounts []ToolAccount) map[string]bool {
	total := make(map[string]int)
	suspended := make(map[string]int)
	for _, acc := range accounts {
		total[acc.Provider]++
		if acc.Suspended {
			suspended[acc.Provider]++
		}
	}
	out := make(map[string]bool)
	for prov, n := range suspended {
		if n > 0 && n == total[prov] {
			out[prov] = true
		}
	}
	return out
}

// InstallationSuspendedAccount returns the suspended account an installation is
// linked to, if any.
func InstallationSuspendedAccount(inst Installation, suspended map[int64]ToolAccount) (ToolAccount, bool) {
	if inst.ToolAccountID == nil {
		return ToolAccount{}, false
	}
	acc, ok := suspended[*inst.ToolAccountID]
	return acc, ok
}

// WithoutSuspendedInstallations drops the installations linked to a suspended
// account, so that automatic selection never sees them.
func WithoutSuspendedInstallations(insts []Installation, accounts []ToolAccount) []Installation {
	suspended := SuspendedAccountIDs(accounts)
	if len(suspended) == 0 {
		return insts
	}
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
		if _, ok := InstallationSuspendedAccount(inst, suspended); ok {
			continue
		}
		out = append(out, inst)
	}
	return out
}

// CheckAccountNotSuspended refuses, with a deterministic 409, a launch or handoff
// whose target account is suspended. accountID is the account of the target
// installation (nil when the installation is linked to none).
func CheckAccountNotSuspended(accountID *int64, accounts []ToolAccount, tool string) *Refusal {
	if accountID == nil {
		return nil
	}
	for _, acc := range accounts {
		if acc.ID != *accountID || !acc.Suspended {
			continue
		}
		name := strings.TrimSpace(acc.Label)
		if name == "" {
			name = acc.Provider
		}
		return Conflict(
			CodeAccountSuspended,
			fmt.Sprintf("Account %q (%s) is suspended: Agora does not use it, even with an explicit tool or model.", name, strings.TrimSpace(tool)),
			"Resume the account in Subscriptions, or pick another tool or model.",
		)
	}
	return nil
}

// CheckToolNotSuspended refuses a tool whose every installation in insts is linked
// to a suspended account. A tool still served by an account in play, or by an
// installation linked to no account, passes.
func CheckToolNotSuspended(tool string, insts []Installation, accounts []ToolAccount) *Refusal {
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	if norm == "" {
		return nil
	}
	suspended := SuspendedAccountIDs(accounts)
	if len(suspended) == 0 {
		return nil
	}
	var hit *Installation
	for i := range insts {
		if !strings.EqualFold(NormalizeToolAlias(insts[i].Tool), norm) {
			continue
		}
		if _, ok := InstallationSuspendedAccount(insts[i], suspended); !ok {
			return nil
		}
		if hit == nil {
			hit = &insts[i]
		}
	}
	if hit == nil {
		return nil
	}
	return CheckAccountNotSuspended(hit.ToolAccountID, accounts, hit.Tool)
}

// AllAccountsSuspendedRefusal is the 409 returned when every tool a machine could
// launch belongs to a suspended account.
func AllAccountsSuspendedRefusal(machine string) *Refusal {
	return Conflict(
		CodeAccountSuspended,
		fmt.Sprintf("Every tool available on machine %q belongs to a suspended account.", machine),
		"Resume an account in Subscriptions, or launch on another machine.",
	)
}
