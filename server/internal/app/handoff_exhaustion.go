package app

// Explicit handoffs toward an exhausted or quota-paused subscription (#912),
// beside the suspension check of handoff_service.go. Kept in its own file to
// stay under the line ceilings.

import (
	"context"
	"fmt"
	"strings"

	"agora/server/internal/domain"
)

// handoffNamesExplicitChoice reports whether a handoff request names its tool or
// its model: only those are refused on an exhausted subscription, arbitration
// already avoids them.
func handoffNamesExplicitChoice(in RequestHandoffInput) bool {
	tool := strings.TrimSpace(in.Tool)
	if tool != "" && !strings.EqualFold(tool, "auto") {
		return true
	}
	return !domain.IsToolOwnPick(in.Model)
}

// handoffMadeByOdea reports whether the handoff is triggered by Odea itself
// (automatic handoff, warm hibernation, continuation): those launches are
// unchanged by #912.
func handoffMadeByOdea(in RequestHandoffInput) bool {
	trigger := strings.TrimSpace(in.TriggerKind)
	return in.KeepContinuation ||
		strings.EqualFold(trigger, domain.HandoffTriggerAuto) ||
		strings.EqualFold(trigger, domain.HandoffTriggerHibernate)
}

// checkHandoffNotExhausted refuses (#912) an explicit handoff — one that names
// its tool or model — toward a subscription with no credit left or paused for
// quota, unless the caller confirmed with confirm_exhausted. The outgoing
// session is left running. A read failure refuses too: like the suspension
// check, the guard must never be skipped silently.
func (s *OrchestrationService) checkHandoffNotExhausted(ctx context.Context, sess domain.SessionDetail, in RequestHandoffInput, targetTool, finalModel string, accountID *int64) error {
	if !handoffNamesExplicitChoice(in) || handoffMadeByOdea(in) || in.ConfirmExhausted || accountID == nil {
		return nil
	}
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
	if err != nil {
		return fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, err)
	}
	var acc *domain.ToolAccount
	for i := range accounts {
		if accounts[i].ID == *accountID {
			acc = &accounts[i]
			break
		}
	}
	if acc == nil {
		return nil
	}
	quotas, err := s.repo.ListQuotasByOwner(ctx, sess.OwnerUserID)
	if err != nil {
		return fmt.Errorf("list quotas for owner %d: %w", sess.OwnerUserID, err)
	}
	if ref := domain.CheckAccountNotExhausted(*acc, targetTool, finalModel, quotas, s.clock.Now().UTC()); ref != nil {
		return ref
	}
	return nil
}
