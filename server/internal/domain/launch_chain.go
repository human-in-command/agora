package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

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

// ChainAliveMaxAge bounds how long a launch chain counts as alive without a
// finished first turn. Some tools never record a token request, so the age is
// the backstop (#1007 C).
const ChainAliveMaxAge = 10 * time.Minute

// FirstTurnOver reports whether a session's first turn is over: as soon as the
// session has written a message or recorded a token request. One single
// definition, shared by the 409, the relay's ChainRunning and the
// duplicate-relaunch rule's NeverWorked (#1007).
func FirstTurnOver(wroteMessage bool, tokenRequests int64) bool {
	return wroteMessage || tokenRequests > 0
}

// ChainAlive reports whether a launch chain is still alive at now: its first turn
// is not over, and the start — the session's, or the launch request's when no
// session declared yet — is less than ChainAliveMaxAge ago.
func ChainAlive(firstTurnOver bool, startedAt, now time.Time) bool {
	if firstTurnOver {
		return false
	}
	return now.Sub(startedAt) < ChainAliveMaxAge
}

// ChainRetryTargetAllowed is the chain's last barrier (#1007 A): a retry must
// have a target account, and that account must not be in the tried list.
func ChainRetryTargetAllowed(accountID *int64, tried []TriedAttempt) bool {
	if accountID == nil || *accountID <= 0 {
		return false
	}
	return !TriedExcludes(tried, *accountID, "")
}

// NoChainCandidateLeft is the refusal a retry's planning returns when the
// arbitration finds no candidate among the subscriptions not yet tried: the chain
// stops and the failure is said as usual (#1007 A).
func NoChainCandidateLeft(role string) *Refusal {
	roleText := strings.TrimSpace(role)
	if roleText == "" {
		roleText = "this role"
	}
	return Conflict(
		apiv3.CodeNoChainCandidate,
		fmt.Sprintf("No subscription left to try for %s: every candidate was refused or already tried.", roleText),
		"The failure is reported in the thread; launch again with an explicit tool, model or account.",
	)
}

// ChainBusyRefusal builds the 409 returned when the same requester asks for the
// same role in the same thread while a launch chain is still alive (#1007 C): a
// launch of the chain is requested, or its session has not finished its first
// turn. The explicit confirmation flag (confirm=true) passes, as for the other
// 409s; the refusal says so.
func ChainBusyRefusal(act Action, role string) *Refusal {
	tool, model := ParamsToolModel(act.Parameters)
	what := strings.TrimSpace(tool)
	if m := strings.TrimSpace(model); m != "" {
		if what != "" {
			what += "/" + m
		} else {
			what = m
		}
	}
	roleText := strings.TrimSpace(role)
	if roleText == "" {
		roleText = "this role"
	}
	why := fmt.Sprintf("Odea is already trying to launch %s in this thread (launch #%d", roleText, act.ID)
	if what != "" {
		why += " on " + what
	}
	why += ")."
	return PreFlightRequired(
		apiv3.CodeLaunchChainRunning,
		why,
		"Wait for the single answer in the thread; retry with --confirm-running (confirm_running=true) to launch anyway.",
	)
}

// ParamsToolModel reads the resolved tool and model of an action's parameters.
func ParamsToolModel(params []byte) (string, string) {
	var m map[string]any
	if err := json.Unmarshal(params, &m); err != nil {
		return "", ""
	}
	tool, _ := m["tool"].(string)
	model, _ := m["model"].(string)
	return tool, model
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
		if len(inst.Accounts) > 0 && len(cp.Accounts) == 0 {
			// Every link of this installation was tried: it leaves the snapshot.
			continue
		}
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

// FilterModelsForTried keeps a model only when an installation of the machine is
// still linked to a non-tried account of its provider that declares the model: an
// account that exists but no installation of this machine uses is not a candidate
// (#1007). accounts and installations are the tried-filtered views; the tried list
// decides what "non-tried" means.
func FilterModelsForTried(models []AvailableModel, accounts []ToolAccount, installations []Installation, tried []TriedAttempt) []AvailableModel {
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
	accByID := make(map[int64]ToolAccount, len(accounts))
	for _, a := range accounts {
		accByID[a.ID] = a
	}
	out := make([]AvailableModel, 0, len(models))
	for _, m := range models {
		if modelServableOnMachine(m, installations, accByID, triedModel) {
			out = append(out, m)
		}
	}
	return out
}

// modelServableOnMachine reports whether some installation of the machine links the
// model's provider to an account that was not tried at account level and did not
// try this exact model (model_gone), and that still declares the model.
func modelServableOnMachine(m AvailableModel, installations []Installation, accByID map[int64]ToolAccount, triedModel map[int64]map[string]bool) bool {
	prov := strings.ToLower(strings.TrimSpace(m.Account))
	tool := strings.ToLower(strings.TrimSpace(m.Tool))
	for _, inst := range installations {
		if strings.ToLower(strings.TrimSpace(inst.Tool)) != tool {
			continue
		}
		for _, ia := range inst.Accounts {
			a, ok := accByID[ia.ToolAccountID]
			if !ok || strings.ToLower(strings.TrimSpace(a.Provider)) != prov {
				continue
			}
			if models := triedModel[a.ID]; models != nil && models[modelKey(m.ID)] {
				continue
			}
			if len(ia.Models) > 0 && !declaresModel(ia.Models, m.ID) {
				continue
			}
			return true
		}
	}
	return false
}

// declaresModel reports whether a JSON array of model ids contains modelID.
func declaresModel(raw []byte, modelID string) bool {
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return true // unreadable list: do not drop the model on a guess
	}
	key := modelKey(modelID)
	for _, m := range list {
		if modelKey(m) == key {
			return true
		}
	}
	return false
}

// RefusalEntry is one subscription a launch chain was refused by, with the cause.
type RefusalEntry struct {
	Provider string `json:"provider"`
	Label    string `json:"label,omitempty"`
	Cause    string `json:"cause"`
}

// RefusalsOfParams reads the accumulated refusals of a launch chain from action
// parameters.
func RefusalsOfParams(params []byte) []RefusalEntry {
	var m map[string]any
	if err := json.Unmarshal(params, &m); err != nil {
		return nil
	}
	raw, ok := m["refusals"].([]any)
	if !ok {
		return nil
	}
	var out []RefusalEntry
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		prov, _ := entry["provider"].(string)
		label, _ := entry["label"].(string)
		cause, _ := entry["cause"].(string)
		if prov != "" || label != "" {
			out = append(out, RefusalEntry{Provider: prov, Label: label, Cause: cause})
		}
	}
	return out
}

// AppendRefusal returns the refusals list with one entry added.
func AppendRefusal(list []RefusalEntry, provider, label, cause string) []RefusalEntry {
	return append(list, RefusalEntry{Provider: strings.TrimSpace(provider), Label: strings.TrimSpace(label), Cause: strings.TrimSpace(cause)})
}

// FormatRefusalList renders the chain's refusals for a server-side line:
// "grok refused: quota exhausted, openrouter refused: network".
func FormatRefusalList(list []RefusalEntry) string {
	parts := make([]string, 0, len(list))
	for _, r := range list {
		name := r.Label
		if name == "" {
			name = r.Provider
		}
		part := name + " refused"
		if r.Cause != "" {
			part += ": " + r.Cause
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

// FormatChainStart renders the start line's chain note: "started with openrouter;
// grok refused: quota exhausted".
func FormatChainStart(currentProvider string, list []RefusalEntry) string {
	s := "started with " + strings.TrimSpace(currentProvider)
	if formatted := FormatRefusalList(list); formatted != "" {
		s += "; " + formatted
	}
	return s
}
