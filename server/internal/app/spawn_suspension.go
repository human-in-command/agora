package app

import (
	"context"
	"encoding/json"
	"strings"

	"agora/server/internal/domain"
)

// claimMachineActions claims the machine's pending actions, then rejects any queued
// launch whose provider was suspended after it was queued (#121): the connector
// never receives it, and the refusal is echoed in the launch threads like any other
// rejected spawn (ReportActionResult posts launch_failed).
func (s *OrchestrationService) claimMachineActions(ctx context.Context, actor domain.Actor, limit int) ([]domain.Action, error) {
	actions, err := s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, limit)
	if err != nil || len(actions) == 0 {
		return actions, err
	}
	return s.rejectSuspendedSpawns(ctx, actor, actions), nil
}

func (s *OrchestrationService) rejectSuspendedSpawns(ctx context.Context, actor domain.Actor, actions []domain.Action) []domain.Action {
	hasSpawn := false
	for _, a := range actions {
		if isSpawnActionType(a.Type) {
			hasSpawn = true
			break
		}
	}
	// A machine actor carries its owner: the suspensions to apply are theirs.
	if !hasSpawn || actor.UserID <= 0 {
		return actions
	}
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, actor.UserID)
	if err != nil {
		s.warnSuspensionCheck("tool accounts lookup failed", err)
		return actions
	}
	if len(domain.SuspendedProviders(accounts)) == 0 {
		return actions
	}
	insts, err := s.repo.ListInstallationsByMachine(ctx, actor.MachineID)
	if err != nil {
		s.warnSuspensionCheck("installations lookup failed", err)
		return actions
	}

	kept := make([]domain.Action, 0, len(actions))
	for _, a := range actions {
		if !isSpawnActionType(a.Type) {
			kept = append(kept, a)
			continue
		}
		ref := suspendedSpawnRefusal(a, insts, accounts)
		if ref == nil {
			kept = append(kept, a)
			continue
		}
		if _, rErr := s.ReportActionResult(ctx, actor, a.ID, ActionResultInput{
			State: domain.ActionStateRejected,
			Error: ref.Why + " " + ref.WhatToDo,
		}); rErr != nil {
			// Not rejected: hand the action over rather than lose it.
			s.warnSuspensionCheck("rejecting a suspended spawn failed", rErr)
			kept = append(kept, a)
		}
	}
	return kept
}

// suspendedSpawnRefusal judges a queued spawn against the current suspensions: its
// target installation first, else the tool named in its parameters.
func suspendedSpawnRefusal(a domain.Action, insts []domain.Installation, accounts []domain.ToolAccount) *domain.Refusal {
	if a.TargetInstallationID != nil {
		for _, inst := range insts {
			if inst.ID == *a.TargetInstallationID {
				if ref := domain.CheckInstallationNotSuspended(inst, accounts); ref != nil {
					return ref
				}
				break
			}
		}
	}
	var params struct {
		Tool string `json:"tool"`
	}
	if len(a.Parameters) > 0 {
		_ = json.Unmarshal(a.Parameters, &params)
	}
	if tool := strings.TrimSpace(params.Tool); tool != "" {
		return domain.CheckToolNotSuspended(tool, insts, accounts)
	}
	return nil
}

func (s *OrchestrationService) warnSuspensionCheck(msg string, err error) {
	if s.logger != nil {
		s.logger.Warn("spawn suspension check: "+msg, "error", err)
	}
}
