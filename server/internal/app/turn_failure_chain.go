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
// thread, role, brief, level, project — is launched again on the next candidate of
// the normal choice, without the subscriptions already tried. It runs inside the
// caller's transaction; it returns nil when there is no candidate left (the
// failure is then said as usual) or nothing to retry.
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

	// The machine of the failed launch, from its own parameters.
	machineID := chainMachineID(failedAct, params)
	if machineID <= 0 {
		return nil, nil
	}
	snap, err := s.loadLaunchMachineSnapshot(txCtx, actor.UserID, machineID)
	if err != nil {
		return nil, err
	}

	// Same project, same usable tools on the machine.
	project := domain.ProjectMarks{}
	usable := domain.WithoutSuspendedInstallations(snap.available, snap.ownerAccounts)
	usable = domain.InstallationsForProject(usable, snap.ownerAccounts, project)

	rank := domain.StandardRank
	if r, ok := params["rank"].(float64); ok && int(r) > 0 {
		rank = int(r)
	}
	board, err := s.loadArbitrationBoard(txCtx, actor.UserID, usable, false)
	if err != nil {
		return nil, err
	}
	board.arb = board.arb.ForProject(project, board.toolAccounts)
	// The subscriptions already tried in this chain are out; the arbiter's tier
	// order (local, then free, then paid) picks among the rest.
	accByProv := make(map[string]int64, len(board.toolAccounts))
	for _, acc := range board.toolAccounts {
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if _, seen := accByProv[prov]; !seen {
			accByProv[prov] = acc.ID
		}
	}
	kept := board.models[:0:0]
	for _, m := range board.models {
		if domain.TriedExcludes(tried, accByProv[strings.ToLower(strings.TrimSpace(m.Account))], m.ID) {
			continue
		}
		kept = append(kept, m)
	}
	board.models = kept
	selected, reason := board.pick(rank)
	if selected == nil {
		return nil, nil // every candidate was tried: the failure is said as usual
	}
	s.recordArbitration(txCtx, actor.UserID, rank, selected, reason, false, "spawn_retry")

	var targetInst *domain.Installation
	for i := range usable {
		if usable[i].Tool == selected.Model.Tool {
			targetInst = &usable[i]
			break
		}
	}
	if targetInst == nil {
		return nil, nil
	}
	targetAccountID := accByProv[strings.ToLower(strings.TrimSpace(selected.Model.Account))]

	// The next action carries the same work, its own choice fact ("odea", so the
	// chain continues after a second failure) and the accumulated tried list.
	next := make(map[string]any, len(params)+4)
	for k, v := range params {
		next[k] = v
	}
	next["tool"] = selected.Model.Tool
	next["model"] = selected.Model.ID
	next["choice"] = domain.ChoiceOdea
	next["tried"] = tried
	populateActionAccountParams(next, &targetAccountID, selected.Model.Account, board.toolAccounts)
	nextJSON, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	created, err := s.repo.CreateAction(txCtx, domain.Action{
		Type:                 domain.ActionTypeSessionSpawn,
		TargetInstallationID: &targetInst.ID,
		TargetToolAccountID:  &targetAccountID,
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

// chainMachineID resolves the machine id of a failed launch action from its
// parameters (the target installation's machine is the same one).
func chainMachineID(act domain.Action, params map[string]any) int64 {
	if mid, ok := params["machine_id"].(float64); ok && int64(mid) > 0 {
		return int64(mid)
	}
	return 0
}
