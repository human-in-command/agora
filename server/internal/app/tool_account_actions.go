package app

import (
	"context"
	"errors"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// AttachToolAccountResult describes the persisted alias between two tool accounts.
type AttachToolAccountResult struct {
	AccountID       int64
	TargetAccountID int64
	Machine         string
}

// SetToolAccountSuspendedResult describes the updated provider suspension state.
type SetToolAccountSuspendedResult struct {
	AccountID int64
	Provider  string
	Suspended bool
}

func actorDecider(actor domain.Actor) string {
	if actor.UserLogin != "" {
		return actor.UserLogin
	}
	return "operator"
}

func choiceState(enabled bool) string {
	if enabled {
		return "confirmed"
	}
	return "excluded"
}

// AttachToolAccount aliases a source tool account onto a distinct target account
// owned by the same operator and using the same provider.
func (s *UIService) AttachToolAccount(ctx context.Context, actor domain.Actor, accountID, targetID int64) (AttachToolAccountResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return AttachToolAccountResult{}, err
	}
	if targetID <= 0 || targetID == accountID {
		return AttachToolAccountResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A distinct target account ID is required in 'to'.",
			"Provide a valid target account ID.",
		)
	}
	srcKey, srcProvider, err := s.repo.GetToolAccountKeyAndProvider(ctx, accountID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return AttachToolAccountResult{}, domain.NotFound(apiv3.CodeNotFound, "Source tool account not found.", "Verify account_id.")
		}
		return AttachToolAccountResult{}, err
	}
	dstProvider, err := s.repo.GetToolAccountProvider(ctx, targetID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return AttachToolAccountResult{}, domain.NotFound(apiv3.CodeNotFound, "Target tool account not found.", "Verify 'to'.")
		}
		return AttachToolAccountResult{}, err
	}
	if srcProvider != dstProvider {
		return AttachToolAccountResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Cannot attach accounts from different providers.",
			"Choose a target account with the same provider.",
		)
	}
	machineName, err := s.repo.AttachToolAccountAlias(ctx, ports.AttachToolAccountParams{
		OwnerUserID:     userID,
		SourceAccountID: accountID,
		SourceKey:       srcKey,
		TargetAccountID: targetID,
		SetAt:           s.clock.Now().UTC(),
		SetByUser:       actorDecider(actor),
	})
	if err != nil {
		return AttachToolAccountResult{}, err
	}
	return AttachToolAccountResult{
		AccountID:       accountID,
		TargetAccountID: targetID,
		Machine:         machineName,
	}, nil
}

// DetachToolAccount removes a machine-scoped alias for a tool account.
func (s *UIService) DetachToolAccount(ctx context.Context, actor domain.Actor, accountID int64, machine string) (string, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return "", err
	}
	mach := strings.TrimSpace(machine)
	if mach == "" {
		return "", domain.InvalidInput(apiv3.CodeInvalidField, "machine is required.", "Provide the machine name.")
	}
	if err := s.repo.DetachToolAccountAlias(ctx, userID, accountID, mach); err != nil {
		return "", err
	}
	return mach, nil
}

func (s *UIService) setToolAccountBoolChoice(
	ctx context.Context,
	actor domain.Actor,
	accountID int64,
	kind string,
	val *bool,
	missingMsg, missingHint string,
) (bool, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return false, err
	}
	if val == nil {
		return false, domain.InvalidInput(apiv3.CodeInvalidField, missingMsg, missingHint)
	}
	exists, err := s.repo.ToolAccountExists(ctx, accountID, userID)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id.")
	}
	if err := s.repo.SetToolAccountChoice(ctx, accountID, kind, choiceState(*val), s.clock.Now().UTC(), actorDecider(actor)); err != nil {
		return false, err
	}
	return *val, nil
}

// SetToolAccountManualOnly toggles the manual_only choice on a tool account.
func (s *UIService) SetToolAccountManualOnly(ctx context.Context, actor domain.Actor, accountID int64, manualOnly *bool) (bool, error) {
	return s.setToolAccountBoolChoice(
		ctx,
		actor,
		accountID,
		"manual_only",
		manualOnly,
		"manual_only boolean is required.",
		"Send {\"manual_only\": true} or {\"manual_only\": false}.",
	)
}

// SetToolAccountAutoPick toggles the auto_pick choice on a tool account.
func (s *UIService) SetToolAccountAutoPick(ctx context.Context, actor domain.Actor, accountID int64, autoPick *bool) (bool, error) {
	return s.setToolAccountBoolChoice(
		ctx,
		actor,
		accountID,
		"auto_pick",
		autoPick,
		"auto_pick boolean is required.",
		"Send {\"auto_pick\": true} or {\"auto_pick\": false}.",
	)
}

// SetToolAccountPreferredTool updates or clears a tool account's preferred tool,
// enforcing single-account tool restrictions when applicable.
func (s *UIService) SetToolAccountPreferredTool(ctx context.Context, actor domain.Actor, accountID int64, rawTool string) (string, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return "", err
	}
	normTool := domain.NormalizeToolAlias(strings.TrimSpace(rawTool))
	if normTool != "" && len(normTool) > 40 {
		return "", domain.InvalidInput(apiv3.CodeInvalidField, "preferred_tool must be at most 40 characters.", "Provide a valid tool name.")
	}
	candidate, err := s.repo.GetToolAccountCandidate(ctx, accountID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id.")
		}
		return "", err
	}
	if normTool != "" && !domain.SupportsParallelAccounts(normTool) {
		existing, err := s.repo.ListParallelToolAccounts(ctx, userID, accountID, normTool)
		if err != nil {
			return "", err
		}
		if ref := domain.CheckParallelAccountAssignment(normTool, existing, candidate); ref != nil {
			return "", ref
		}
	}
	if err := s.repo.UpdateToolAccountPreferredTool(ctx, accountID, userID, normTool); err != nil {
		return "", err
	}
	return normTool, nil
}

// SetToolAccountBillingTier overrides or clears the billing tier for a tool account.
func (s *UIService) SetToolAccountBillingTier(ctx context.Context, actor domain.Actor, accountID int64, nextOverride domain.BillingTier) (ports.SetToolAccountBillingTierResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return ports.SetToolAccountBillingTierResult{}, err
	}
	res, err := s.repo.SetToolAccountBillingTier(ctx, ports.SetToolAccountBillingTierParams{
		OwnerUserID:  userID,
		AccountID:    accountID,
		NextOverride: nextOverride,
		Now:          s.clock.Now().UTC(),
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.SetToolAccountBillingTierResult{}, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id.")
		}
		return ports.SetToolAccountBillingTierResult{}, err
	}
	return res, nil
}

// SetToolAccountSuspended suspends or resumes all accounts of the account's provider
// owned by the operator.
func (s *UIService) SetToolAccountSuspended(ctx context.Context, actor domain.Actor, accountID int64, suspended *bool) (SetToolAccountSuspendedResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return SetToolAccountSuspendedResult{}, err
	}
	if suspended == nil {
		return SetToolAccountSuspendedResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"suspended boolean is required.",
			"Send {\"suspended\": true} or {\"suspended\": false}.",
		)
	}
	provider, err := s.repo.GetToolAccountProvider(ctx, accountID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetToolAccountSuspendedResult{}, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id.")
		}
		return SetToolAccountSuspendedResult{}, err
	}
	err = s.repo.SetProviderSuspendedChoice(ctx, ports.SetProviderSuspendedParams{
		OwnerUserID: userID,
		Provider:    provider,
		State:       choiceState(*suspended),
		DecidedAt:   s.clock.Now().UTC(),
		DecidedBy:   actorDecider(actor),
	})
	if err != nil {
		return SetToolAccountSuspendedResult{}, err
	}
	return SetToolAccountSuspendedResult{
		AccountID: accountID,
		Provider:  provider,
		Suspended: *suspended,
	}, nil
}
