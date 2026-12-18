package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// Unified failure -> retry_at cooldown management for free-tier accounts
// (OpenRouter, OpenCode Zen, etc.). Failures advance capabilities.backoff;
// once backoff.until passes, the next real launch candidate tries again and
// a successful launch clears the backoff counter back to zero.

func (s *OrchestrationService) updateFreeAccountBackoffAfterAction(
	ctx context.Context,
	actor domain.Actor,
	act domain.Action,
	in ActionResultInput,
	payload map[string]any,
	now time.Time,
) {
	if !isSpawnActionType(act.Type) || actor.UserID <= 0 {
		return
	}
	switch act.State {
	case domain.ActionStateFailed:
		reason := extractActionFailureReason(in, payload)
		s.recordFreeAccountFailureBackoff(ctx, actor.UserID, actor.MachineID, act, reason, nil, now)
	case domain.ActionStateDone:
		// A launch that holds the single trial of its account is over only at its
		// first successful turn (ReportTurnSuccess), not when the process started.
		s.clearFreeAccountBackoffOnSuccess(ctx, actor.UserID, actor.MachineID, act, false, now)
	}
}

func (s *OrchestrationService) recordFreeAccountFailureBackoff(
	ctx context.Context,
	ownerUserID, machineID int64,
	act domain.Action,
	reason string,
	minUntil *time.Time,
	now time.Time,
) {
	if ownerUserID <= 0 {
		return
	}
	if minUntil == nil && !domain.IsFreeFailureTriggeringBackoff(reason) {
		return
	}
	acc, ok := s.resolveActionFreeAccount(ctx, ownerUserID, machineID, act)
	if !ok {
		return
	}
	if err := s.recordFreeAccountBackoffInTx(ctx, acc, reason, minUntil, now); err != nil && s.logger != nil {
		s.logger.Warn("free account backoff update failed", "account_id", acc.ID, "provider", acc.Provider, "error", err)
	}
}

func (s *OrchestrationService) clearFreeAccountBackoffOnSuccess(
	ctx context.Context,
	ownerUserID, machineID int64,
	act domain.Action,
	afterTurn bool,
	now time.Time,
) {
	if ownerUserID <= 0 {
		return
	}
	acc, ok := s.resolveActionFreeAccount(ctx, ownerUserID, machineID, act)
	if !ok || domain.ReadAccountBackoff(acc.Capabilities) == nil {
		return
	}
	if !afterTurn && domain.TrialUntil(acc.Capabilities, now.UTC()) != nil {
		return
	}
	cleared := domain.WriteAccountBackoff(acc.Capabilities, nil)
	if _, err := s.repo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID:  acc.OwnerUserID,
		Provider:     acc.Provider,
		Label:        acc.Label,
		Type:         acc.Type,
		Capabilities: cleared,
		Key:          acc.Key,
	}); err != nil && s.logger != nil {
		s.logger.Warn("free account backoff clear failed", "account_id", acc.ID, "provider", acc.Provider, "error", err)
	}
}

// recordFreeAccountBackoffInTx persists an advanced retry_at backoff on a
// BillingTierFree account. Non-free accounts are left untouched.
func (s *OrchestrationService) recordFreeAccountBackoffInTx(
	ctx context.Context,
	acc domain.ToolAccount,
	reason string,
	minUntil *time.Time,
	now time.Time,
) error {
	if domain.EffectiveAccountBillingTier(acc) != domain.BillingTierFree {
		return nil
	}
	prev := domain.ReadAccountBackoff(acc.Capabilities)
	next := domain.AdvanceAccountBackoff(prev, reason, now, minUntil)
	updatedCaps := domain.WriteAccountBackoff(acc.Capabilities, &next)
	_, err := s.repo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID:  acc.OwnerUserID,
		Provider:     acc.Provider,
		Label:        acc.Label,
		Type:         acc.Type,
		Capabilities: updatedCaps,
		Key:          acc.Key,
	})
	return err
}

func (s *OrchestrationService) resolveActionFreeAccount(
	ctx context.Context,
	ownerUserID, machineID int64,
	act domain.Action,
) (domain.ToolAccount, bool) {
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil || len(accounts) == 0 {
		return domain.ToolAccount{}, false
	}
	byID := make(map[int64]domain.ToolAccount, len(accounts))
	for _, a := range accounts {
		byID[a.ID] = a
	}
	if act.TargetToolAccountID != nil && *act.TargetToolAccountID > 0 {
		if acc, ok := byID[*act.TargetToolAccountID]; ok {
			return acc, domain.EffectiveAccountBillingTier(acc) == domain.BillingTierFree
		}
	}
	if acc, matched := s.findInstallationAccount(ctx, machineID, act.TargetInstallationID, byID); matched {
		return acc, domain.EffectiveAccountBillingTier(acc) == domain.BillingTierFree
	}
	return findFreeAccountFromActionParams(act.Parameters, accounts)
}

func (s *OrchestrationService) findInstallationAccount(
	ctx context.Context,
	machineID int64,
	instID *int64,
	byID map[int64]domain.ToolAccount,
) (domain.ToolAccount, bool) {
	if instID == nil || *instID <= 0 || machineID <= 0 {
		return domain.ToolAccount{}, false
	}
	insts, err := s.repo.ListInstallationsByMachine(ctx, machineID)
	if err != nil {
		return domain.ToolAccount{}, false
	}
	for _, inst := range insts {
		if inst.ID == *instID && inst.ToolAccountID != nil {
			acc, ok := byID[*inst.ToolAccountID]
			return acc, ok
		}
	}
	return domain.ToolAccount{}, false
}

func findFreeAccountFromActionParams(raw []byte, accounts []domain.ToolAccount) (domain.ToolAccount, bool) {
	var params struct {
		Tool     string `json:"tool"`
		Model    string `json:"model"`
		Provider string `json:"provider"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &params)
	}
	prov := domain.ResolveUsageSessionProvider(params.Provider, params.Model, params.Tool, params.Tool)
	if prov == "" {
		return domain.ToolAccount{}, false
	}
	for _, acc := range accounts {
		if strings.EqualFold(strings.TrimSpace(acc.Provider), prov) &&
			domain.EffectiveAccountBillingTier(acc) == domain.BillingTierFree {
			return acc, true
		}
	}
	return domain.ToolAccount{}, false
}

// resolveOutOfCreditToolAccount resolves the target tool account for an
// out-of-credit event with strict precedence:
//  1. An account bound to the reporting active (non-retired) machine's
//     installations (preferring an installation matching tool, if supplied);
//  2. Otherwise, an account for the same provider bound to at least one active
//     machine (via GetToolAccountByOwnerAndProvider);
//  3. Otherwise, an unbound legacy/orphan account for that provider, or a newly
//     created default account when none exists.
func (s *OrchestrationService) resolveOutOfCreditToolAccount(ctx context.Context, actor domain.Actor, prov, tool string) (domain.ToolAccount, error) {
	if _, retired, err := s.repo.GetMachineOwnership(ctx, actor.MachineID); err == nil && !retired {
		if insts, instErr := s.repo.ListInstallationsByMachine(ctx, actor.MachineID); instErr == nil && len(insts) > 0 {
			if accounts, accErr := s.repo.ListToolAccountsByOwner(ctx, actor.UserID); accErr == nil && len(accounts) > 0 {
				if acc, ok := pickMachineBoundToolAccount(insts, accounts, prov, tool); ok {
					return acc, nil
				}
			}
		}
	}
	acc, err := s.repo.GetToolAccountByOwnerAndProvider(ctx, actor.UserID, prov)
	if errors.Is(err, domain.ErrNotFound) {
		return s.repo.UpsertToolAccount(ctx, domain.ToolAccount{
			OwnerUserID: actor.UserID,
			Provider:    prov,
			Label:       prov,
			Type:        "subscription",
			Key:         prov + ":default",
		})
	}
	return acc, err
}

func pickMachineBoundToolAccount(insts []domain.Installation, accounts []domain.ToolAccount, prov, tool string) (domain.ToolAccount, bool) {
	byID := indexProviderAccounts(accounts, prov)
	if len(byID) == 0 {
		return domain.ToolAccount{}, false
	}
	if normTool := domain.NormalizeToolAlias(strings.TrimSpace(tool)); normTool != "" {
		if acc, ok := matchToolInstallationAccount(insts, normTool, byID); ok {
			return acc, true
		}
	}
	for _, inst := range insts {
		if acc, ok := matchInstallationToolAccount(inst, byID); ok {
			return acc, true
		}
	}
	return domain.ToolAccount{}, false
}

func indexProviderAccounts(accounts []domain.ToolAccount, prov string) map[int64]domain.ToolAccount {
	byID := make(map[int64]domain.ToolAccount, len(accounts))
	for _, a := range accounts {
		if strings.EqualFold(strings.TrimSpace(a.Provider), prov) {
			byID[a.ID] = a
		}
	}
	return byID
}

func matchToolInstallationAccount(insts []domain.Installation, normTool string, byID map[int64]domain.ToolAccount) (domain.ToolAccount, bool) {
	for _, inst := range insts {
		if !strings.EqualFold(domain.NormalizeToolAlias(inst.Tool), normTool) {
			continue
		}
		if acc, ok := matchInstallationToolAccount(inst, byID); ok {
			return acc, true
		}
	}
	return domain.ToolAccount{}, false
}

func matchInstallationToolAccount(inst domain.Installation, byID map[int64]domain.ToolAccount) (domain.ToolAccount, bool) {
	if inst.ToolAccountID != nil && *inst.ToolAccountID > 0 {
		if acc, ok := byID[*inst.ToolAccountID]; ok {
			return acc, true
		}
	}
	for _, ia := range inst.Accounts {
		if acc, ok := byID[ia.ToolAccountID]; ia.ToolAccountID > 0 && ok {
			return acc, true
		}
	}
	return domain.ToolAccount{}, false
}

// claimLaunchTrialInTx takes the single trial of a free account for a launch aimed at
// it once its pause ended without a time the tool gave (domain/free_trial.go), in
// the launch's own transaction. A launch that lost it to another is refused; one
// that confirmed the exhausted account does not take it.
func (s *OrchestrationService) claimLaunchTrialInTx(txCtx context.Context, input launchCreationInput) error {
	if input.sel.targetAccountID == nil || input.in.ConfirmExhausted {
		return nil
	}
	for _, acc := range input.ownerAccounts {
		if acc.ID != *input.sel.targetAccountID {
			continue
		}
		if domain.EffectiveAccountBillingTier(acc) != domain.BillingTierFree ||
			domain.TrialOutcomeOf(acc.Capabilities, input.now) != domain.TrialClaimable {
			return nil
		}
		until := input.now.Add(domain.TrialWindow)
		claimed, err := s.repo.ClaimAccountTrial(txCtx, acc.ID, input.now, until)
		if err != nil {
			return err
		}
		if !claimed {
			return domain.TrialRefusal(acc, until)
		}
		return nil
	}
	return nil
}

// clearFreeAccountBackoffAfterTurn ends the pause of a free account, and with it the
// single trial, at the first successful turn of the session launched on it. A turn
// clears unconditionally, so it needs no instant.
func (s *OrchestrationService) clearFreeAccountBackoffAfterTurn(ctx context.Context, sess domain.SessionDetail) {
	act, err := s.repo.FindSpawnActionForSession(ctx, sess.ID, sess.MachineID, sess.SessionKey)
	if err != nil {
		return
	}
	s.clearFreeAccountBackoffOnSuccess(ctx, sess.OwnerUserID, sess.MachineID, act, true, time.Time{})
}
