package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Refusal code when assigning a second account to a tool that does not support
// multiple accounts in parallel.
const CodeParallelAccountsUnsupported apiv3.RefusalCode = "parallel_accounts_unsupported"

// Refusal code when attempting to override the billing tier of a local account.
const CodeLocalBillingTierProtected apiv3.RefusalCode = "local_billing_tier_protected"

// Account type values matching the tool_accounts.type schema constraint.
const (
	AccountTypeSubscription = "subscription"
	AccountTypeAPI          = "api"
	AccountTypeLocal        = "local"
)

// LocalAccountProvider: the provider of every account of type local. The
// machine's local endpoint has its own id (provider_id in the machine
// configuration) — that id stays in the account's key and in the models'
// prefix, never in the provider, whoever declares the account.
const LocalAccountProvider = AccountTypeLocal

// NormalizeToolAccount: the account rules that hold whoever declares the
// account and whatever the connector's version — an account of type local
// has the provider "local". Applied once, where every account input goes
// through (the accounts upsert).
func NormalizeToolAccount(acc ToolAccount) ToolAccount {
	if strings.EqualFold(strings.TrimSpace(acc.Type), AccountTypeLocal) {
		acc.Provider = LocalAccountProvider
	}
	return acc
}

// BillingTier classifies how an account is billed for ordered automatic choice:
// local endpoints first, then free accounts, then paid accounts.
type BillingTier string

const (
	BillingTierLocal BillingTier = "local"
	BillingTierFree  BillingTier = "free"
	BillingTierPaid  BillingTier = "paid"
)

// AllBillingTiers returns every canonical billing tier value, in preference order for
// ordered automatic account choice: local endpoints first, then free, then paid.
func AllBillingTiers() []BillingTier {
	return []BillingTier{BillingTierLocal, BillingTierFree, BillingTierPaid}
}

// ParseBillingTier normalizes raw (trimmed, lowercased) and reports whether it names one
// of the canonical billing tiers; an empty or unknown value returns ("", false).
func ParseBillingTier(raw string) (BillingTier, bool) {
	t := BillingTier(strings.ToLower(strings.TrimSpace(raw)))
	for _, v := range AllBillingTiers() {
		if t == v {
			return t, true
		}
	}
	return "", false
}

// InstallationAccount represents one account bound to a machine tool installation
// (row in installation_accounts).
type InstallationAccount struct {
	InstallationID int64
	ToolAccountID  int64
	Provider       string
	Label          string
	IsDefault      bool
	Models         []byte
	MaxSlots       *int
	AvailableSlots *int
	Available      *bool
	Status         string
	Warm           *bool
	MeasuredAt     *time.Time
}

// IsValidAccountType reports whether t is a valid tool_accounts.type value.
func IsValidAccountType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case AccountTypeSubscription, AccountTypeAPI, AccountTypeLocal:
		return true
	default:
		return false
	}
}

// IsValidBillingTier reports whether t is a valid tool_accounts.billing_tier value.
func IsValidBillingTier(t string) bool {
	switch BillingTier(strings.ToLower(strings.TrimSpace(t))) {
	case BillingTierLocal, BillingTierFree, BillingTierPaid:
		return true
	default:
		return false
	}
}

// IsValidBillingTierOverride reports whether t is a valid operator override value
// ('free' or 'paid' — the strict 2-state choice; empty is not accepted anymore).
func IsValidBillingTierOverride(t string) bool {
	switch BillingTier(strings.ToLower(strings.TrimSpace(t))) {
	case BillingTierFree, BillingTierPaid:
		return true
	default:
		return false
	}
}

// EffectiveBillingTier resolves the effective billing tier from a detected tier
// and an optional operator override. Local accounts remain protected and cannot
// be overridden to free or paid.
func EffectiveBillingTier(detected, override BillingTier) BillingTier {
	det := NormalizeBillingTier(detected, "")
	if det == BillingTierLocal {
		return BillingTierLocal
	}
	switch BillingTier(strings.ToLower(strings.TrimSpace(string(override)))) {
	case BillingTierFree:
		return BillingTierFree
	case BillingTierPaid:
		return BillingTierPaid
	}
	return det
}

// EffectiveAccountBillingTier resolves the effective billing tier of a ToolAccount,
// keeping local accounts protected regardless of any override value.
func EffectiveAccountBillingTier(acc ToolAccount) BillingTier {
	return EffectiveBillingTier(NormalizeBillingTier(acc.BillingTier, acc.Type), acc.BillingTierOverride)
}

// EffectiveAutoPick resolves whether an unmeasured account is eligible for
// automatic selection from its persisted tool_account_choices(kind='auto_pick')
// state ('confirmed', 'excluded', or empty when absent) and its effective
// billing tier. Confirmed returns true, excluded returns false, and an absent
// row defaults to true on free accounts (and false otherwise).
func EffectiveAutoPick(choiceState string, effectiveTier BillingTier) bool {
	switch strings.ToLower(strings.TrimSpace(choiceState)) {
	case "confirmed":
		return true
	case "excluded":
		return false
	default:
		return effectiveTier == BillingTierFree
	}
}

// CheckBillingTierOverride validates an operator override change on a tool account.
// Local accounts are protected with a deterministic 409 Conflict refusal; anything but
// the strict 2-state choice ("free" or "paid", never empty) returns a 422 invalid_field
// refusal.
func CheckBillingTierOverride(detected BillingTier, accountType string, override BillingTier) *Refusal {
	if NormalizeBillingTier(detected, accountType) == BillingTierLocal {
		return Conflict(
			CodeLocalBillingTierProtected,
			"Local inference accounts always stay in the local billing tier and cannot be overridden.",
			"Only non-local accounts can be overridden to free or paid.",
		)
	}
	if !IsValidBillingTierOverride(string(override)) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("billing_tier_override %q is invalid.", override),
			"Use \"free\" or \"paid\".",
		)
	}
	return nil
}

// IsValidInstallationAccountStatus reports whether s is empty or a valid
// installation_accounts.status value ('ready', 'busy', 'offline').
func IsValidInstallationAccountStatus(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "ready", "busy", "offline":
		return true
	default:
		return false
	}
}

// NormalizeBillingTier resolves the effective billing tier of an account,
// defaulting local accounts to "local" and all others to "paid".
func NormalizeBillingTier(tier BillingTier, accountType string) BillingTier {
	switch BillingTier(strings.ToLower(strings.TrimSpace(string(tier)))) {
	case BillingTierLocal:
		return BillingTierLocal
	case BillingTierFree:
		return BillingTierFree
	case BillingTierPaid:
		return BillingTierPaid
	}
	if strings.EqualFold(strings.TrimSpace(accountType), AccountTypeLocal) {
		return BillingTierLocal
	}
	return BillingTierPaid
}

// keylessProviders declares the providers a tool is served by without any
// account, at no cost.
var keylessProviders = map[string]bool{
	"opencode": true,
}

// DefaultAccountBillingTier is the tier of the default account Odea opens for
// provider when a machine names none: free for a keyless provider, else ""
// (nothing detected, the account type decides).
func DefaultAccountBillingTier(provider string) BillingTier {
	if keylessProviders[strings.ToLower(strings.TrimSpace(provider))] {
		return BillingTierFree
	}
	return ""
}

func billingTierRank(tier BillingTier) int {
	switch tier {
	case BillingTierLocal:
		return 0
	case BillingTierFree:
		return 1
	default:
		return 2
	}
}

// parallelAccountTools declares which CLI tools support multiple accounts in
// parallel on a single machine installation. Single-config tools return false
// in this phase (documented limitation).
var parallelAccountTools = map[string]bool{
	"opencode": true,
	"pi":       true,
	"dsh":      true,
}

// SupportsParallelAccounts reports whether tool supports attaching several
// distinct accounts in parallel on the same machine installation.
func SupportsParallelAccounts(tool string) bool {
	return parallelAccountTools[strings.ToLower(NormalizeToolAlias(tool))]
}

// IsNativeProvider reports whether provider is the tool's own provider, the
// one ahead of third-party routers in within-family ordering of automatic choice.
func IsNativeProvider(tool, provider string) bool {
	native := ProviderOfTool(tool)
	if native == "" {
		return false
	}
	return strings.EqualFold(native, strings.TrimSpace(provider))
}

// requiresKnownModel declares the tools whose connector refuses a launch when no
// model is known: they never fall back to their own default, which may be paid.
var requiresKnownModel = map[string]bool{
	"opencode": true,
	"pi":       true,
	"dsh":      true,
}

// RequiresKnownModel reports whether tool cannot be launched without a model
// declared by its installation.
func RequiresKnownModel(tool string) bool {
	return requiresKnownModel[strings.ToLower(NormalizeToolAlias(tool))]
}

// LocalAccountHasCapacity checks whether a local account binding on an
// installation can accept a new automatic launch. Ground truth (rule 5):
// requires both server-side active session count (ended_at IS NULL) below
// max_slots AND installation-reported available == true with available_slots > 0
// when reported. Unknown availability (Available == nil) is never picked.
func LocalAccountHasCapacity(ia InstallationAccount, activeSessions int) (bool, string) {
	if ia.Available == nil {
		return false, "unknown_availability"
	}
	status := strings.ToLower(strings.TrimSpace(ia.Status))
	if !*ia.Available || status == "offline" {
		return false, "local_unavailable"
	}
	if status == "busy" {
		return false, "local_busy"
	}
	if ia.AvailableSlots != nil && *ia.AvailableSlots <= 0 {
		return false, "local_full"
	}
	if ia.MaxSlots != nil && activeSessions >= *ia.MaxSlots {
		return false, "local_full"
	}
	return true, ""
}

// CountActiveSessionsByAccount counts open sessions per tool_account_id.
func CountActiveSessionsByAccount(sessions []ArbitrationSession) map[int64]int {
	counts := make(map[int64]int)
	for _, s := range sessions {
		if s.ToolAccountID != nil && *s.ToolAccountID > 0 {
			counts[*s.ToolAccountID]++
		}
	}
	return counts
}

// CheckParallelAccountAssignment refuses assigning a second distinct account to
// a tool whose SupportsParallelAccounts capability is false, returning a 409
// Conflict naming the account already attached.
func CheckParallelAccountAssignment(tool string, existing []ToolAccount, candidate ToolAccount) *Refusal {
	normTool := NormalizeToolAlias(tool)
	if normTool == "" || SupportsParallelAccounts(normTool) {
		return nil
	}
	for _, acc := range existing {
		if (candidate.ID > 0 && acc.ID == candidate.ID) ||
			(strings.TrimSpace(candidate.Key) != "" && strings.EqualFold(strings.TrimSpace(acc.Key), strings.TrimSpace(candidate.Key))) {
			return nil
		}
	}
	if len(existing) == 0 {
		return nil
	}
	current := existing[0]
	currentName := strings.TrimSpace(current.Label)
	if currentName == "" {
		currentName = current.Provider
	}
	return Conflict(
		CodeParallelAccountsUnsupported,
		fmt.Sprintf("Tool %q does not support multiple accounts in parallel: account %q (%s) is already attached.", normTool, currentName, current.Provider),
		fmt.Sprintf("Detach or replace account %q before assigning another account to %q, or use a tool that supports parallel accounts.", currentName, normTool),
	)
}

// BillingTiersOf maps each provider (lowercase) to its best (lowest-cost)
// billing tier among the owner's accounts.
func BillingTiersOf(accounts []ToolAccount) map[string]BillingTier {
	out := make(map[string]BillingTier, len(accounts))
	for _, acc := range accounts {
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if prov == "" {
			continue
		}
		tier := EffectiveAccountBillingTier(acc)
		if prev, ok := out[prov]; !ok || billingTierRank(tier) < billingTierRank(prev) {
			out[prov] = tier
		}
	}
	return out
}

// LocalUnavailableOf evaluates local accounts attached to installations against
// server-side active session counts and returns the refusal reason for each
// local provider that currently has no usable capacity.
func LocalUnavailableOf(installations []Installation, accounts []ToolAccount, activeByAccount map[int64]int) map[string]string {
	accByID := make(map[int64]ToolAccount, len(accounts))
	localProvs := make(map[string]bool)
	for _, acc := range accounts {
		accByID[acc.ID] = acc
		if EffectiveAccountBillingTier(acc) == BillingTierLocal {
			if prov := strings.ToLower(strings.TrimSpace(acc.Provider)); prov != "" {
				localProvs[prov] = true
			}
		}
	}
	if len(localProvs) == 0 {
		return map[string]string{}
	}
	usable := make(map[string]bool)
	reasons := make(map[string]string)
	for _, inst := range installations {
		for _, ia := range inst.Accounts {
			acc, ok := accByID[ia.ToolAccountID]
			if !ok || EffectiveAccountBillingTier(acc) != BillingTierLocal {
				continue
			}
			prov := strings.ToLower(strings.TrimSpace(acc.Provider))
			if prov == "" {
				continue
			}
			active := activeByAccount[ia.ToolAccountID]
			if okCap, reason := LocalAccountHasCapacity(ia, active); okCap {
				usable[prov] = true
			} else if reasons[prov] == "" {
				reasons[prov] = reason
			}
		}
	}
	out := make(map[string]string)
	for prov := range localProvs {
		if usable[prov] {
			continue
		}
		if r := reasons[prov]; r != "" {
			out[prov] = r
		} else {
			out[prov] = "unknown_availability"
		}
	}
	return out
}

// QuotaPausedProviders reports free-tier providers currently paused after a
// quota refusal (recorded in account capabilities backoff until a future time).
func QuotaPausedProviders(accounts []ToolAccount, now time.Time) map[string]bool {
	out := make(map[string]bool)
	for _, acc := range accounts {
		if EffectiveAccountBillingTier(acc) != BillingTierFree {
			continue
		}
		if hasActiveQuotaBackoff(acc.Capabilities, now) || TrialHeld(acc.Capabilities, now) {
			if prov := strings.ToLower(strings.TrimSpace(acc.Provider)); prov != "" {
				out[prov] = true
			}
		}
	}
	return out
}

func hasActiveQuotaBackoff(capabilities []byte, now time.Time) bool {
	if len(capabilities) == 0 {
		return false
	}
	var doc struct {
		Backoff *struct {
			Until string `json:"until"`
		} `json:"backoff"`
	}
	if json.Unmarshal(capabilities, &doc) != nil || doc.Backoff == nil || strings.TrimSpace(doc.Backoff.Until) == "" {
		return false
	}
	until, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(doc.Backoff.Until))
	if err != nil {
		until, err = time.Parse(time.RFC3339, strings.TrimSpace(doc.Backoff.Until))
		if err != nil {
			return false
		}
	}
	return now.Before(until)
}
