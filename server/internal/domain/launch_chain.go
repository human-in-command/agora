package domain

import (
	"encoding/json"
	"strings"

	"agora/shared/apiv3"
)

// Launch chain (#1007): when the first turn of a launch fails on a subscription,
// Odea launches again on the next one of the normal choice. The chain is a linked
// list of actions (ParentActionID); each action's parameters carry the accumulated
// "tried" list, so no other state is needed.
const (
	// ChoiceOdea marks a launch whose tool and model Odea chose (a level was
	// asked, nothing imposed). Only such a launch is retried on another
	// subscription.
	ChoiceOdea = "odea"
	// ChoiceRequester marks a launch whose tool, model, effort or account the
	// requester imposed. An older action without the field counts as this one.
	ChoiceRequester = "requester"
)

// LaunchChoice reports who chose the launch's tool and model: the requester as
// soon as it gave a tool, a model, an effort or an account; Odea otherwise.
func LaunchChoice(tool, model, effort string, accountGiven bool) string {
	if strings.TrimSpace(tool) != "" || strings.TrimSpace(model) != "" ||
		strings.TrimSpace(effort) != "" || accountGiven {
		return ChoiceRequester
	}
	return ChoiceOdea
}

// ChoiceOfParams reads the choice fact from action parameters, written before
// the resolution. An action without the field (older) counts as requester: no
// retry for it.
func ChoiceOfParams(params []byte) string {
	var m map[string]any
	if err := json.Unmarshal(params, &m); err != nil {
		return ChoiceRequester
	}
	if c, _ := m["choice"].(string); c == ChoiceOdea {
		return ChoiceOdea
	}
	return ChoiceRequester
}

// RetryableFirstTurnFailure reports whether a failed first turn may launch again
// on another subscription (#1007): the kinds quota, model_gone, network and
// sign_in, and only when the requester had let Odea choose (choice "odea").
func RetryableFirstTurnFailure(kind apiv3.TurnFailureKind, choice string) bool {
	if choice != ChoiceOdea {
		return false
	}
	switch kind {
	case apiv3.TurnFailureQuota, apiv3.TurnFailureModelGone, apiv3.TurnFailureNetwork, apiv3.TurnFailureSignIn:
		return true
	}
	return false
}

// TriedAttempt is one attempt of a launch chain: the account, plus the model when
// the failure was model_gone — the account still works then, so another model of
// it may be tried. An empty model excludes the whole account.
type TriedAttempt struct {
	Account int64  `json:"account"`
	Model   string `json:"model,omitempty"`
}

// TriedOfParams reads the accumulated tried list from action parameters.
func TriedOfParams(params []byte) []TriedAttempt {
	var m map[string]any
	if err := json.Unmarshal(params, &m); err != nil {
		return nil
	}
	raw, ok := m["tried"].([]any)
	if !ok {
		return nil
	}
	var out []TriedAttempt
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		acc, _ := entry["account"].(float64)
		model, _ := entry["model"].(string)
		if acc > 0 {
			out = append(out, TriedAttempt{Account: int64(acc), Model: model})
		}
	}
	return out
}

// AppendTried returns the tried list with one attempt added: the whole account
// after a quota, network or sign-in failure, only the model after model_gone.
func AppendTried(tried []TriedAttempt, accountID int64, model string, modelGone bool) []TriedAttempt {
	attempt := TriedAttempt{Account: accountID}
	if modelGone {
		attempt.Model = model
	}
	return append(tried, attempt)
}

// TriedExcludes reports whether a candidate (account, model) was already tried in
// the chain: an entry with an empty model excludes the whole account, a model_gone
// entry only its own model.
func TriedExcludes(tried []TriedAttempt, accountID int64, model string) bool {
	for _, t := range tried {
		if t.Account != accountID {
			continue
		}
		if t.Model == "" || t.Model == model {
			return true
		}
	}
	return false
}

// FilterAccountsForTried drops the accounts tried at the account level (an entry
// with an empty model). Model-level entries (model_gone) keep their account: it
// still works, another model of it may be tried.
func FilterAccountsForTried(accounts []ToolAccount, tried []TriedAttempt) []ToolAccount {
	if len(tried) == 0 {
		return accounts
	}
	drop := make(map[int64]bool)
	for _, t := range tried {
		if t.Model == "" {
			drop[t.Account] = true
		}
	}
	if len(drop) == 0 {
		return accounts
	}
	out := make([]ToolAccount, 0, len(accounts))
	for _, a := range accounts {
		if !drop[a.ID] {
			out = append(out, a)
		}
	}
	return out
}

// FilterInstallationsForTried applies the tried list to the installations' account
// links: an account-level entry removes the whole link (the account is out, but
// another account of the same provider stays); a model-level entry removes only
// that model from the link's declared list.
func FilterInstallationsForTried(installations []Installation, tried []TriedAttempt) []Installation {
	if len(tried) == 0 {
		return installations
	}
	dropAcc := make(map[int64]bool)
	dropModel := make(map[int64]map[string]bool)
	for _, t := range tried {
		if t.Model == "" {
			dropAcc[t.Account] = true
		} else {
			if dropModel[t.Account] == nil {
				dropModel[t.Account] = make(map[string]bool)
			}
			dropModel[t.Account][modelKey(t.Model)] = true
		}
	}
	if len(dropAcc) == 0 && len(dropModel) == 0 {
		return installations
	}
	out := make([]Installation, 0, len(installations))
	for _, inst := range installations {
		cp := inst
		cp.Accounts = filterInstallationAccounts(inst.Accounts, dropAcc, dropModel)
		out = append(out, cp)
	}
	return out
}

func filterInstallationAccounts(ias []InstallationAccount, dropAcc map[int64]bool, dropModel map[int64]map[string]bool) []InstallationAccount {
	if len(ias) == 0 {
		return ias
	}
	out := make([]InstallationAccount, 0, len(ias))
	for _, ia := range ias {
		if dropAcc[ia.ToolAccountID] {
			continue
		}
		cp := ia
		if models := dropModel[ia.ToolAccountID]; len(models) > 0 && len(ia.Models) > 0 {
			cp.Models = filterDeclaredModels(ia.Models, models)
		}
		out = append(out, cp)
	}
	return out
}

// modelKey normalizes a model id for comparison (lowercase, bare, dots to dashes).
func modelKey(modelID string) string {
	return strings.ReplaceAll(CanonicalModelID(BareModelID(modelID)), ".", "-")
}

// filterDeclaredModels removes the dropped model ids from a JSON array of strings.
func filterDeclaredModels(raw []byte, drop map[string]bool) []byte {
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return raw
	}
	kept := make([]string, 0, len(list))
	for _, m := range list {
		if !drop[modelKey(m)] {
			kept = append(kept, m)
		}
	}
	if len(kept) == len(list) {
		return raw
	}
	out, err := json.Marshal(kept)
	if err != nil {
		return raw
	}
	return out
}

// FilterModelsForTried drops the models no non-tried account can serve: a model
// whose provider has no account left after the account-level tried entries, or
// whose every remaining account tried this exact model (model_gone). Accounts of
// the same provider that were not tried keep the model eligible.
func FilterModelsForTried(models []AvailableModel, accounts []ToolAccount, tried []TriedAttempt) []AvailableModel {
	if len(tried) == 0 || len(models) == 0 {
		return models
	}
	triedAcc := make(map[int64]bool)
	triedModel := make(map[int64]map[string]bool)
	for _, t := range tried {
		if t.Model == "" {
			triedAcc[t.Account] = true
		} else {
			if triedModel[t.Account] == nil {
				triedModel[t.Account] = make(map[string]bool)
			}
			triedModel[t.Account][modelKey(t.Model)] = true
		}
	}
	// remaining accounts per provider
	byProv := make(map[string][]ToolAccount)
	for _, a := range accounts {
		if triedAcc[a.ID] {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(a.Provider))
		byProv[prov] = append(byProv[prov], a)
	}
	out := make([]AvailableModel, 0, len(models))
	for _, m := range models {
		prov := strings.ToLower(strings.TrimSpace(m.Account))
		accs := byProv[prov]
		if len(accs) == 0 {
			continue // no account of this provider left
		}
		drop := true
		for _, a := range accs {
			if triedModel[a.ID] == nil || !triedModel[a.ID][modelKey(m.ID)] {
				drop = false
				break
			}
		}
		if drop {
			continue // every remaining account tried this exact model
		}
		out = append(out, m)
	}
	return out
}
