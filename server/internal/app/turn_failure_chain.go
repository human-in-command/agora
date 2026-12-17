package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// spawnChainRetry creates the next launch of a retry chain (#1007): the first
// turn of an Odea-chosen launch failed with a retryable kind, so the same work —
// thread, role, brief, level, project — is planned again through the normal launch
// path (planLaunch), with the subscriptions already tried excluded. It runs inside
// the caller's transaction and returns nil when no candidate passes the guards (the
// failure is then said as usual).
func (s *OrchestrationService) spawnChainRetry(
	txCtx context.Context,
	actor domain.Actor,
	failedAct domain.Action,
	kind apiv3.TurnFailureKind,
	cause string,
	now time.Time,
) (*domain.Action, error) {
	var params map[string]any
	if err := json.Unmarshal(failedAct.Parameters, &params); err != nil {
		return nil, nil // unreadable parameters: no retry
	}
	in, prepared, reqActor, tried := chainRetryRequest(actor, failedAct, params, kind)
	// A retry's refusal is not posted: the failure line is already said.
	rc := launchRefusalContext{role: in.Role, machineName: in.Machine}
	plan, err := s.planLaunch(txCtx, reqActor, in, prepared, rc, tried)
	if err != nil {
		if asRefusal(err) != nil {
			return nil, nil // no candidate left: the failure is said as usual
		}
		return nil, err // a real error goes up
	}
	if plan == nil {
		return nil, nil
	}
	// Last barrier: a retry must have a target account, and it must not be one
	// already tried — otherwise the chain would loop on the same subscription.
	if !domain.ChainRetryTargetAllowed(plan.sel.targetAccountID, tried) {
		return nil, nil
	}
	prov, label := s.refusedSubscription(txCtx, reqActor, failedAct, params)
	nextJSON, err := json.Marshal(chainRetryParams(failedAct.Parameters, params, plan, tried, prov, label, cause))
	if err != nil {
		return nil, err
	}
	created, err := s.repo.CreateAction(txCtx, domain.Action{
		Type:                 domain.ActionTypeSessionSpawn,
		TargetInstallationID: plan.sel.targetInstID,
		TargetToolAccountID:  plan.sel.targetAccountID,
		RequesterKind:        failedAct.RequesterKind,
		RequesterAgentID:     failedAct.RequesterAgentID,
		RequesterSessionID:   failedAct.RequesterSessionID,
		RequesterHandle:      failedAct.RequesterHandle,
		OriginThreadID:       failedAct.OriginThreadID,
		ParentActionID:       &failedAct.ID,
		Depth:                failedAct.Depth + 1,
		State:                domain.ActionStateRequested,
		Parameters:           nextJSON,
		RequestedAt:          now,
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

// chainRetryRequest rebuilds the original launch request from the failed action's
// parameters: the same thread, role, brief, level and project, with nothing imposed
// (the chain only runs for an Odea-chosen launch), plus the accumulated tried list.
func chainRetryRequest(
	actor domain.Actor,
	failedAct domain.Action,
	params map[string]any,
	kind apiv3.TurnFailureKind,
) (LaunchSessionInput, launchPrepared, domain.Actor, []domain.TriedAttempt) {
	str := func(key string) string {
		v, _ := params[key].(string)
		return strings.TrimSpace(v)
	}
	num := func(key string) int64 {
		v, _ := params[key].(float64)
		return int64(v)
	}
	tried := domain.TriedOfParams(failedAct.Parameters)
	accountNum, _ := params["tool_account_id"].(float64)
	model, _ := params["model"].(string)
	tried = domain.AppendTried(tried, int64(accountNum), model, kind == apiv3.TurnFailureModelGone)

	origin := failedAct.OriginThreadID
	if origin == nil || *origin <= 0 {
		if o := num("origin_thread_id"); o > 0 {
			origin = &o
		}
	}
	in := LaunchSessionInput{
		ThreadID:       num("thread_id"),
		OriginThreadID: deref(origin),
		Machine:        str("machine"),
		Level:          str("level"),
		Role:           str("role"),
		Brief:          str("brief"),
		Repo:           str("repo"),
		CWD:            str("cwd"),
		Confirm:        true,
	}
	prepared := launchPrepared{
		originThreadID: in.OriginThreadID,
		machineName:    in.Machine,
		sel:            launchSelection{},
	}
	reqActor := domain.Actor{UserID: actor.UserID, Kind: domain.ActorOperator}
	if failedAct.RequesterKind == "agent" {
		reqActor.Kind = domain.ActorSession
		reqActor.SessionID = deref(failedAct.RequesterSessionID)
		reqActor.AgentID = deref(failedAct.RequesterAgentID)
	}
	return in, prepared, reqActor, tried
}

// refusedSubscription names the subscription the failed action ran on, for the
// chain's refusal list: the parameters first, then the account itself — the plan's
// snapshot no longer lists the tried accounts, so the owner's list is read.
func (s *OrchestrationService) refusedSubscription(
	txCtx context.Context,
	reqActor domain.Actor,
	failedAct domain.Action,
	params map[string]any,
) (string, string) {
	// The account the failed action ran on wins over the parameters, which may
	// still carry the previous attempt's fields (#1007).
	failedAccID := failedAct.TargetToolAccountID
	if failedAccID == nil {
		if id, _ := params["tool_account_id"].(float64); id > 0 {
			v := int64(id)
			failedAccID = &v
		}
	}
	if failedAccID != nil {
		if accounts, err := s.repo.ListToolAccountsByOwner(txCtx, reqActor.UserID); err == nil {
			for i := range accounts {
				acc := &accounts[i]
				if acc.ID == *failedAccID {
					return acc.Provider, acc.Label
				}
			}
		}
	}
	prov := providerOfAction(failedAct)
	label, _ := params["account_label"].(string)
	return prov, strings.TrimSpace(label)
}

// chainRetryParams builds the next action's parameters: the same work, the new
// selection, its own choice fact ("odea", so the chain continues after a second
// failure), the accumulated tried list and refusals, and the new model's effort.
func chainRetryParams(
	failedParams []byte,
	params map[string]any,
	plan *launchPlan,
	tried []domain.TriedAttempt,
	prov, label, cause string,
) map[string]any {
	next := make(map[string]any, len(params)+5)
	for k, v := range params {
		next[k] = v
	}
	// The copied parameters still carry the previous attempt's account fields:
	// drop them before the new selection fills them, so a stale provider or
	// account never rides along (#1007).
	for _, k := range []string{"provider", "tool_account_id", "account_label", "account_key", "account_type"} {
		delete(next, k)
	}
	next["tool"] = plan.sel.tool
	next["model"] = plan.sel.model
	next["machine_id"] = plan.mach.ID
	next["machine"] = plan.mach.Name
	next["choice"] = domain.ChoiceOdea
	next["tried"] = tried
	// The chain's refusals travel with the action: the start line says them, and
	// the last failure line lists them.
	next["refusals"] = domain.AppendRefusal(domain.RefusalsOfParams(failedParams), prov, label, cause)
	if plan.sel.effort != "" {
		next["reasoning"] = plan.sel.effort
	} else {
		delete(next, "reasoning")
	}
	populateActionAccountParams(next, plan.sel.targetAccountID, plan.sel.provider, plan.snap.ownerAccounts)
	return next
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// providerOfAction reads the provider the failed action ran on.
func providerOfAction(act domain.Action) string {
	var m map[string]any
	if err := json.Unmarshal(act.Parameters, &m); err != nil {
		return ""
	}
	prov, _ := m["provider"].(string)
	return strings.TrimSpace(prov)
}
