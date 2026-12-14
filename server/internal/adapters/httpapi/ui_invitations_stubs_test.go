package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UIInvitationsRepository = (*fakeUIRepo)(nil)
	_ ports.UIInvitationsRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, nil
}

func (s *stubUIRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}

func (s *stubUIRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, nil
}

func (s *stubUIRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}
