package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIOrgMembersRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUIEraseRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUIInvitationsRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUIOrgAdminRepo)(nil)
)

func (s *stubToolAccountUIRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubToolAccountUIRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubToolAccountUIRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubToolAccountUIRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubToolAccountUIRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubToolAccountUIRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubToolAccountUIRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubMachineActionsUIRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubMachineActionsUIRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubMachineActionsUIRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubMachineActionsUIRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubMachineActionsUIRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubMachineActionsUIRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubMachineActionsUIRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubUIOperationsRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubUIOperationsRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubUIOperationsRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubUIOperationsRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOperationsRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOperationsRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubUIOperationsRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubUIThreadSettingsRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubUIThreadSettingsRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubUIThreadSettingsRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubUIThreadSettingsRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIThreadSettingsRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIThreadSettingsRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubUIThreadSettingsRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubUILaunchRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubUILaunchRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubUILaunchRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubUILaunchRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUILaunchRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUILaunchRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubUILaunchRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubUIEraseRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubUIEraseRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubUIEraseRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubUIEraseRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIEraseRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIEraseRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubUIEraseRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubUIInvitationsRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubUIInvitationsRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubUIInvitationsRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubUIInvitationsRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIInvitationsRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIInvitationsRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubUIInvitationsRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}

func (s *stubUIOrgAdminRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}
func (s *stubUIOrgAdminRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (s *stubUIOrgAdminRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (s *stubUIOrgAdminRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOrgAdminRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOrgAdminRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}
func (s *stubUIOrgAdminRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}
