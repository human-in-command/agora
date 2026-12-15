package app

import (
	"context"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// persistToolAccountQuotas upserts the quota windows of one tool-account
// declaration; deferred or erroring pushes persist nothing.
func (s *OrchestrationService) persistToolAccountQuotas(
	txCtx context.Context,
	actor domain.Actor,
	it ConnectorToolAccountInput,
	acc domain.ToolAccount,
	errMsg string,
	now time.Time,
) ([]domain.QuotaWindow, error) {
	if it.Deferred || errMsg != "" {
		return nil, nil
	}
	rel := strings.ToLower(strings.TrimSpace(it.Reliability))
	if rel != "official" && rel != "observed" && rel != "assumed" {
		rel = "observed"
	}
	saved := make([]domain.QuotaWindow, 0, len(it.Quotas))
	for _, q := range it.Quotas {
		win := domain.NormalizeQuotaWindow(q.Window)
		if win == "" {
			continue
		}
		qw, err := s.repo.UpsertQuota(txCtx, actor.UserID, domain.QuotaWindow{
			ToolAccountID: acc.ID,
			Scope:         strings.ToLower(strings.TrimSpace(q.Scope)),
			WindowName:    win,
			Utilization:   q.Utilization,
			ResetsAt:      q.ResetsAt,
			MeasuredAt:    now,
			Source:        "connector",
			Reliability:   rel,
			Machine:       actor.MachineName,
		})
		if err != nil {
			return nil, err
		}
		saved = append(saved, qw)
	}
	return saved, nil
}

// maybeAutoConfirmToolAccount confirms a tool account on its very first
// declaration on a machine, so that a freshly discovered account is usable
// without a manual confirmation round-trip. An existing human decision is
// never overwritten: any prior tool_account choice — confirmed, excluded, or
// recorded under a legacy numeric account ID — keeps precedence, and a
// connector pushing "excluded" never confirms anything. It returns the state
// to persist in the declaration and whether a new choice was written.
func (s *OrchestrationService) maybeAutoConfirmToolAccount(
	ctx context.Context,
	machineID int64,
	key string,
	acc domain.ToolAccount,
	pushedState string,
	now time.Time,
) (string, bool, error) {
	if normalizeChoiceState(pushedState) == "excluded" {
		return pushedState, false, nil
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, machineID)
	if err != nil {
		return pushedState, false, err
	}
	legacyKey := strconv.FormatInt(acc.ID, 10)
	for _, c := range domain.AlignChoiceSpellings(choices) {
		if normalizeChoiceKind(c.Kind) != "tool_account" {
			continue
		}
		if c.Key == key || c.Key == acc.Key || c.Key == legacyKey {
			return pushedState, false, nil
		}
	}
	if _, err := s.repo.UpsertInventoryChoice(ctx, domain.InventoryChoice{
		MachineID: machineID,
		Kind:      "tool_account",
		Key:       key,
		State:     "confirmed",
		DecidedAt: now,
		DecidedBy: "auto",
	}); err != nil {
		return pushedState, false, err
	}
	return "confirmed", true, nil
}
