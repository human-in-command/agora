package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.ToolAccountActionsRepository = (*fakeUIRepo)(nil)
	_ ports.ToolAccountActionsRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) GetToolAccountKeyAndProvider(context.Context, int64, int64) (string, string, error) {
	return "", "", nil
}

func (s *stubUIRepo) GetToolAccountProvider(context.Context, int64, int64) (string, error) {
	return "", nil
}

func (s *stubUIRepo) AttachToolAccountAlias(context.Context, ports.AttachToolAccountParams) (string, error) {
	return "ui", nil
}

func (s *stubUIRepo) DetachToolAccountAlias(context.Context, int64, int64, string) error {
	return nil
}

func (s *stubUIRepo) ToolAccountExists(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) SetToolAccountChoice(context.Context, int64, string, string, time.Time, string) error {
	return nil
}

func (s *stubUIRepo) GetToolAccountCandidate(context.Context, int64, int64) (domain.ToolAccount, error) {
	return domain.ToolAccount{}, nil
}

func (s *stubUIRepo) ListParallelToolAccounts(context.Context, int64, int64, string) ([]domain.ToolAccount, error) {
	return nil, nil
}

func (s *stubUIRepo) UpdateToolAccountPreferredTool(context.Context, int64, int64, string) error {
	return nil
}

func (s *stubUIRepo) SetToolAccountBillingTier(context.Context, ports.SetToolAccountBillingTierParams) (ports.SetToolAccountBillingTierResult, error) {
	return ports.SetToolAccountBillingTierResult{}, nil
}

func (s *stubUIRepo) SetProviderSuspendedChoice(context.Context, ports.SetProviderSuspendedParams) error {
	return nil
}
