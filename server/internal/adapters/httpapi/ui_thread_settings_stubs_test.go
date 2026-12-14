package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.UIThreadSettingsRepository = (*fakeUIRepo)(nil)
	_ ports.UIThreadSettingsRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) PinThread(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) SetThreadPinMark(context.Context, int64, int64, string, *string, time.Time) (time.Time, error) {
	return time.Time{}, nil
}

func (s *stubUIRepo) UnpinThread(context.Context, int64, int64) error {
	return nil
}

func (s *stubUIRepo) UpdateThreadAccess(context.Context, int64, string) error {
	return nil
}

func (s *stubUIRepo) IsAgentThreadParticipant(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) OpenThreadToTeam(context.Context, int64) error {
	return nil
}

func (s *stubUIRepo) SetRepoColorSlot(context.Context, int64, string, int, string, time.Time) error {
	return nil
}

func (s *stubUIRepo) SetRepoCustomColor(context.Context, int64, string, string, string, time.Time, int) error {
	return nil
}

func (s *stubUIRepo) DismissJoinRequest(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) RejectJoinRequest(context.Context, int64, int64, string) (ports.RejectedJoinRequest, error) {
	return ports.RejectedJoinRequest{}, domain.ErrNotFound
}
