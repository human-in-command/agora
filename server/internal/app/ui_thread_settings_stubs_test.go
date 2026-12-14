package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.UIThreadSettingsRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIThreadSettingsRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIThreadSettingsRepository = (*stubUIOperationsRepo)(nil)
)

func (s *stubToolAccountUIRepo) PinThread(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) SetThreadPinMark(context.Context, int64, int64, string, *string, time.Time) (time.Time, error) {
	return time.Time{}, nil
}
func (s *stubToolAccountUIRepo) UnpinThread(context.Context, int64, int64) error {
	return nil
}
func (s *stubToolAccountUIRepo) UpdateThreadAccess(context.Context, int64, string) error {
	return nil
}
func (s *stubToolAccountUIRepo) IsAgentThreadParticipant(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) OpenThreadToTeam(context.Context, int64) error {
	return nil
}
func (s *stubToolAccountUIRepo) SetRepoColorSlot(context.Context, int64, string, int, string, time.Time) error {
	return nil
}
func (s *stubToolAccountUIRepo) SetRepoCustomColor(context.Context, int64, string, string, string, time.Time, int) error {
	return nil
}
func (s *stubToolAccountUIRepo) DismissJoinRequest(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) RejectJoinRequest(context.Context, int64, int64, string) (ports.RejectedJoinRequest, error) {
	return ports.RejectedJoinRequest{}, domain.ErrNotFound
}

func (s *stubMachineActionsUIRepo) PinThread(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) SetThreadPinMark(context.Context, int64, int64, string, *string, time.Time) (time.Time, error) {
	return time.Time{}, nil
}
func (s *stubMachineActionsUIRepo) UnpinThread(context.Context, int64, int64) error {
	return nil
}
func (s *stubMachineActionsUIRepo) UpdateThreadAccess(context.Context, int64, string) error {
	return nil
}
func (s *stubMachineActionsUIRepo) IsAgentThreadParticipant(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) OpenThreadToTeam(context.Context, int64) error {
	return nil
}
func (s *stubMachineActionsUIRepo) SetRepoColorSlot(context.Context, int64, string, int, string, time.Time) error {
	return nil
}
func (s *stubMachineActionsUIRepo) SetRepoCustomColor(context.Context, int64, string, string, string, time.Time, int) error {
	return nil
}
func (s *stubMachineActionsUIRepo) DismissJoinRequest(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) RejectJoinRequest(context.Context, int64, int64, string) (ports.RejectedJoinRequest, error) {
	return ports.RejectedJoinRequest{}, domain.ErrNotFound
}

func (s *stubUIOperationsRepo) PinThread(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) SetThreadPinMark(context.Context, int64, int64, string, *string, time.Time) (time.Time, error) {
	return time.Time{}, nil
}
func (s *stubUIOperationsRepo) UnpinThread(context.Context, int64, int64) error {
	return nil
}
func (s *stubUIOperationsRepo) UpdateThreadAccess(context.Context, int64, string) error {
	return nil
}
func (s *stubUIOperationsRepo) IsAgentThreadParticipant(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) OpenThreadToTeam(context.Context, int64) error {
	return nil
}
func (s *stubUIOperationsRepo) SetRepoColorSlot(context.Context, int64, string, int, string, time.Time) error {
	return nil
}
func (s *stubUIOperationsRepo) SetRepoCustomColor(context.Context, int64, string, string, string, time.Time, int) error {
	return nil
}
func (s *stubUIOperationsRepo) DismissJoinRequest(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) RejectJoinRequest(context.Context, int64, int64, string) (ports.RejectedJoinRequest, error) {
	return ports.RejectedJoinRequest{}, domain.ErrNotFound
}
