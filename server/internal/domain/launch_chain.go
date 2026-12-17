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
