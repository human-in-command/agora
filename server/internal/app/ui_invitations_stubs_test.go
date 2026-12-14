package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UIInvitationsRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIInvitationsRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIInvitationsRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIInvitationsRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIInvitationsRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIInvitationsRepository = (*stubUIEraseRepo)(nil)
)

func (s *stubToolAccountUIRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}
func (s *stubToolAccountUIRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (s *stubToolAccountUIRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}
func (s *stubToolAccountUIRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}

func (s *stubMachineActionsUIRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}
func (s *stubMachineActionsUIRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (s *stubMachineActionsUIRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}
func (s *stubMachineActionsUIRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}

func (s *stubUIOperationsRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}
func (s *stubUIOperationsRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (s *stubUIOperationsRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}
func (s *stubUIOperationsRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}

func (s *stubUIThreadSettingsRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (s *stubUIThreadSettingsRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}
func (s *stubUIThreadSettingsRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}

func (s *stubUILaunchRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}
func (s *stubUILaunchRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (s *stubUILaunchRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}
func (s *stubUILaunchRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}

func (s *stubUIEraseRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}
func (s *stubUIEraseRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (s *stubUIEraseRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}
func (s *stubUIEraseRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}
