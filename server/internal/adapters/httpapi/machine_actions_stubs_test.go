package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.MachineActionsRepository = (*fakeUIRepo)(nil)
	_ ports.MachineActionsRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) GetOwnedMachine(context.Context, int64, int64) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}

func (s *stubUIRepo) RevokeMachine(context.Context, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}

func (s *stubUIRepo) WithdrawMachine(context.Context, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}

func (s *stubUIRepo) MergeMachine(context.Context, int64, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}

func (s *stubUIRepo) GetOwnedToolAccountKey(context.Context, int64, int64) (string, error) {
	return "", domain.ErrNotFound
}

func (s *stubUIRepo) UpsertInventoryChoice(context.Context, int64, string, string, string, time.Time, string) error {
	return nil
}

func (s *stubUIRepo) SetIgnoredRepository(context.Context, int64, string, bool, time.Time, string) error {
	return nil
}
