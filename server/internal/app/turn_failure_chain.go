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
	now time.Time,
) (*domain.Action, error) {
	var params map[string]any
	if err := json.Unmarshal(failedAct.Parameters, &params); err != nil {
		return nil, nil // unreadable parameters: no retry
	}
	tried := domain.TriedOfParams(failedAct.Parameters)
	accountNum, _ := params["tool_account_id"].(float64)
	model, _ := params["model"].(string)
	tried = domain.AppendTried(tried, int64(accountNum), model, kind == apiv3.TurnFailureModelGone)

	str := func(key string) string {
		v, _ := params[key].(string)
		return strings.TrimSpace(v)
	}
	num := func(key string) int64 {
		v, _ := params[key].(float64)
		return int64(v)
	}
	origin := failedAct.OriginThreadID
	if origin == nil || *origin <= 0 {
		if o := num("origin_thread_id"); o > 0 {
			origin = &o
		}
	}
	// The request again, with nothing imposed: a level only, so the whole
	// selection pipeline (machine, project marks, choice, guards) runs as it did
	// for the original launch.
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
	// A retry's refusal is not posted: the failure line is already said.
	rc := launchRefusalContext{role: in.Role, machineName: in.Machine}
	plan, err := s.planLaunch(txCtx, reqActor, in, prepared, rc, tried)
	if err != nil || plan == nil {
		return nil, nil // no candidate left: the failure is said as usual
	}

	// The next action carries the same work, its own choice fact ("odea", so the
	// chain continues after a second failure) and the accumulated tried list. The
	// effort is the new model's, not the failed attempt's.
	next := make(map[string]any, len(params)+5)
	for k, v := range params {
		next[k] = v
	}
	next["tool"] = plan.sel.tool
	next["model"] = plan.sel.model
	next["machine_id"] = plan.mach.ID
	next["machine"] = plan.mach.Name
	next["choice"] = domain.ChoiceOdea
	next["tried"] = tried
	if plan.sel.effort != "" {
		next["reasoning"] = plan.sel.effort
	} else {
		delete(next, "reasoning")
	}
	populateActionAccountParams(next, plan.sel.targetAccountID, plan.sel.provider, plan.snap.ownerAccounts)
	nextJSON, err := json.Marshal(next)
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

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
