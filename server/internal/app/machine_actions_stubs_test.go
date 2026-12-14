package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.MachineActionsRepository = (*stubToolAccountUIRepo)(nil)

func (s *stubToolAccountUIRepo) GetOwnedMachine(context.Context, int64, int64) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}

func (s *stubToolAccountUIRepo) RevokeMachine(context.Context, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}

func (s *stubToolAccountUIRepo) WithdrawMachine(context.Context, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}

func (s *stubToolAccountUIRepo) MergeMachine(context.Context, int64, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}

func (s *stubToolAccountUIRepo) GetOwnedToolAccountKey(context.Context, int64, int64) (string, error) {
	return "", domain.ErrNotFound
}

func (s *stubToolAccountUIRepo) UpsertInventoryChoice(context.Context, int64, string, string, string, time.Time, string) error {
	return nil
}

func (s *stubToolAccountUIRepo) SetIgnoredRepository(context.Context, int64, string, bool, time.Time, string) error {
	return nil
}
