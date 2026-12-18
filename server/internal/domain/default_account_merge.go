package domain

import "strings"

// Alias origins: who wrote a tool_account_aliases row. A closed list.
const (
	// AliasOriginUser: an operator attached the account by hand; the alias
	// holds until the operator detaches it.
	AliasOriginUser = "user"
	// AliasOriginAuto: the server merged a default account into the only
	// identified account of its provider; the alias holds only while that
	// account stays the only one.
	AliasOriginAuto = "auto"
)

// DefaultAccountKey: the key the server gives an account when the connector
// reported none: "<provider>:default".
func DefaultAccountKey(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + ":default"
}

// IsDefaultAccountKey reports whether key is the default key of provider.
func IsDefaultAccountKey(provider, key string) bool {
	return strings.EqualFold(strings.TrimSpace(key), DefaultAccountKey(provider))
}

// AccountMergeFacts: what the merge rule reads of one account of a provider.
type AccountMergeFacts struct {
	ID  int64
	Key string
	// Carried: a live machine's installation still lists the account.
	Carried bool
}

// AccountMergePlan: the default account to fold into the identified one.
type AccountMergePlan struct {
	GhostID  int64
	TargetID int64
}

// PlanDefaultAccountMerge decides whether the default account of provider is
// a ghost to merge: it is not carried by any installation any more, and the
// owner has exactly one identified account at this provider. Anything else
// moves nothing: two candidates are a guess, and a carried account is in use.
func PlanDefaultAccountMerge(provider string, accounts []AccountMergeFacts) (AccountMergePlan, bool) {
	var ghost, target AccountMergeFacts
	identified := 0
	for _, a := range accounts {
		if IsDefaultAccountKey(provider, a.Key) {
			ghost = a
			continue
		}
		identified++
		target = a
	}
	if ghost.ID == 0 || ghost.Carried || identified != 1 {
		return AccountMergePlan{}, false
	}
	return AccountMergePlan{GhostID: ghost.ID, TargetID: target.ID}, true
}

// SoleAccountID: the only account of the provider, when there is exactly one;
// a keyless report may be bound to it. With two or more, nothing is guessed.
func SoleAccountID(accounts []AccountMergeFacts) (int64, bool) {
	if len(accounts) != 1 {
		return 0, false
	}
	return accounts[0].ID, true
}

// AccountChoice: one owner mark on a tool account (tool_account_choices).
type AccountChoice struct {
	Kind  string
	State string
}

// MergeAccountChoices decides the marks of a merge. The marks of the target
// win: a mark of the ghost is copied only when the target has none of the same
// kind. Discarded lists the ghost marks that lost to a different state of the
// target, so that the audit log can say which one was set aside.
func MergeAccountChoices(ghost, target []AccountChoice) (copied, discarded []AccountChoice) {
	have := make(map[string]string, len(target))
	for _, c := range target {
		have[c.Kind] = c.State
	}
	for _, c := range ghost {
		state, ok := have[c.Kind]
		switch {
		case !ok:
			copied = append(copied, c)
		case state != c.State:
			discarded = append(discarded, c)
		}
	}
	return copied, discarded
}

// AliasApplies decides whether an alias redirects a keyless or default-keyed
// report: a user alias always does; an automatic one only while its provider
// has a single identified account.
func AliasApplies(origin string, identifiedAccounts int) bool {
	if origin == AliasOriginAuto {
		return identifiedAccounts == 1
	}
	return true
}
