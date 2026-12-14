package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIOrgAdminRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubUIEraseRepo)(nil)
	_ ports.UIOrgAdminRepository = (*stubUIInvitationsRepo)(nil)
)

func (s *stubToolAccountUIRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubToolAccountUIRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubToolAccountUIRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubToolAccountUIRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubToolAccountUIRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubToolAccountUIRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubToolAccountUIRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubToolAccountUIRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}

func (s *stubMachineActionsUIRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubMachineActionsUIRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubMachineActionsUIRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubMachineActionsUIRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubMachineActionsUIRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubMachineActionsUIRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubMachineActionsUIRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubMachineActionsUIRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}

func (s *stubUIOperationsRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubUIOperationsRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubUIOperationsRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubUIOperationsRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIOperationsRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubUIOperationsRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIOperationsRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubUIOperationsRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}

func (s *stubUIThreadSettingsRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubUIThreadSettingsRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubUIThreadSettingsRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubUIThreadSettingsRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIThreadSettingsRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubUIThreadSettingsRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIThreadSettingsRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubUIThreadSettingsRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}

func (s *stubUILaunchRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubUILaunchRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubUILaunchRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubUILaunchRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubUILaunchRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUILaunchRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUILaunchRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubUILaunchRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUILaunchRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubUILaunchRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}

func (s *stubUIEraseRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubUIEraseRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubUIEraseRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubUIEraseRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubUIEraseRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIEraseRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIEraseRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubUIEraseRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIEraseRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubUIEraseRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}

func (s *stubUIInvitationsRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (s *stubUIInvitationsRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (s *stubUIInvitationsRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (s *stubUIInvitationsRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (s *stubUIInvitationsRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIInvitationsRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIInvitationsRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (s *stubUIInvitationsRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIInvitationsRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, nil
}
func (s *stubUIInvitationsRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}
