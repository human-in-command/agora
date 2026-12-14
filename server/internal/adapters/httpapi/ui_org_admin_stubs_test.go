package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIOrgAdminRepository = (*fakeUIRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}

func (s *stubUIRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}

func (s *stubUIRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}

func (s *stubUIRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}

func (s *stubUIRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}

func (s *stubUIRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}

func (s *stubUIRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}

func (s *stubUIRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}
