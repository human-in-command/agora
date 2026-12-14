package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIAvailabilitiesWriteRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIEraseRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIInvitationsRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIOrgAdminRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIOrgMembersRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIAvailabilitiesReadRepo)(nil)
)

func (s *stubToolAccountUIRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubToolAccountUIRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubToolAccountUIRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubToolAccountUIRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubToolAccountUIRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubToolAccountUIRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubToolAccountUIRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubToolAccountUIRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubToolAccountUIRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubToolAccountUIRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubMachineActionsUIRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubMachineActionsUIRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubMachineActionsUIRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubMachineActionsUIRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubMachineActionsUIRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubMachineActionsUIRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubMachineActionsUIRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubMachineActionsUIRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubMachineActionsUIRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubMachineActionsUIRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIOperationsRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIOperationsRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIOperationsRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIOperationsRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIOperationsRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIOperationsRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIOperationsRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIOperationsRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOperationsRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIOperationsRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIThreadSettingsRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIThreadSettingsRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIThreadSettingsRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIThreadSettingsRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIThreadSettingsRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIThreadSettingsRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIThreadSettingsRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIThreadSettingsRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUILaunchRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUILaunchRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUILaunchRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUILaunchRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUILaunchRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUILaunchRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUILaunchRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUILaunchRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUILaunchRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUILaunchRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUILaunchRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUILaunchRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIEraseRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIEraseRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIEraseRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIEraseRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIEraseRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIEraseRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIEraseRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIEraseRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIEraseRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIEraseRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIEraseRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIEraseRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIInvitationsRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIInvitationsRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIInvitationsRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIInvitationsRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIInvitationsRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIInvitationsRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIInvitationsRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIInvitationsRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIInvitationsRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIInvitationsRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIInvitationsRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIInvitationsRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIOrgAdminRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIOrgAdminRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIOrgAdminRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIOrgAdminRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgAdminRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgAdminRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIOrgAdminRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIOrgAdminRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIOrgAdminRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIOrgAdminRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOrgAdminRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIOrgAdminRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIOrgMembersRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIOrgMembersRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIOrgMembersRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIOrgMembersRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgMembersRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgMembersRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIOrgMembersRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIOrgMembersRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIOrgMembersRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIOrgMembersRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIOrgMembersRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIOrgMembersRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIAvailabilitiesReadRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIAvailabilitiesReadRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIAvailabilitiesReadRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIAvailabilitiesReadRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIAvailabilitiesReadRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIAvailabilitiesReadRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}
