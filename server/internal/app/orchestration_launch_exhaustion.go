package app

// Explicit launches on an exhausted or quota-paused subscription (#912): the
// deterministic 409 of the domain, applied where the account and model are
// resolved. Kept in its own file to stay under the line ceilings.

import (
	"context"
	"strings"

	"agora/server/internal/domain"
)

// launchNamesExplicitChoice reports whether a launch request names its tool or
// its model: only those are refused on an exhausted subscription, the automatic
// choice already avoids them. A standing availability launch names neither in
// the request (its tool and model come from the availability), like Odea's own
// picks.
func launchNamesExplicitChoice(in LaunchSessionInput) bool {
	if in.AvailabilityID != nil && *in.AvailabilityID > 0 {
		return false
	}
	tool := strings.TrimSpace(in.Tool)
	if tool != "" && !strings.EqualFold(tool, "auto") {
		return true
	}
	return !domain.IsToolOwnPick(in.Model)
}

// checkLaunchNotExhausted refuses (#912) an explicit launch aimed at a
// subscription with no credit left or paused for quota, unless the caller
// confirmed with confirm_exhausted. The check runs once the quadruplet resolved
// the target account and model, so a model named alone is judged on the
// provider of the chosen installation. A failed quota read does not block:
// an unknown quota never does.
func (s *OrchestrationService) checkLaunchNotExhausted(ctx context.Context, actor domain.Actor, in LaunchSessionInput, rc launchRefusalContext, sel launchSelection, snap launchMachineSnapshot) *domain.Refusal {
	if !launchNamesExplicitChoice(in) || in.ConfirmExhausted || sel.targetAccountID == nil {
		return nil
	}
	var acc *domain.ToolAccount
	for i := range snap.ownerAccounts {
		if snap.ownerAccounts[i].ID == *sel.targetAccountID {
			acc = &snap.ownerAccounts[i]
			break
		}
	}
	if acc == nil {
		return nil
	}
	var quotas []domain.QuotaWindow
	if q, err := s.repo.ListQuotasByOwner(ctx, actor.UserID); err == nil {
		quotas = q
	}
	ref := domain.CheckAccountNotExhausted(*acc, sel.tool, sel.model, quotas, s.clock.Now().UTC())
	if ref != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
	}
	return ref
}
