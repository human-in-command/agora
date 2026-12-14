package httpapi

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.RepoApprovalRepository = (*fakeMachineRepo)(nil)

func (f *fakeMachineRepo) GetMachineOwnerUserID(context.Context, int64) (int64, error) {
	return 0, domain.ErrNotFound
}

func (f *fakeMachineRepo) FindActiveMachineForApproval(context.Context, int64, string, int64) (ports.MachineOwnerTarget, error) {
	return ports.MachineOwnerTarget{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) GetRepositoryInventoryChoiceState(context.Context, int64, string) (string, error) {
	return "", domain.ErrNotFound
}

func (f *fakeMachineRepo) ListIgnoredRepoKeysForMachine(context.Context, int64) ([]string, error) {
	return nil, nil
}

func (f *fakeMachineRepo) FindInstallationForRepoApproval(context.Context, int64, string) (ports.MachineInstallationCapsRow, error) {
	return ports.MachineInstallationCapsRow{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) UpdateInstallationCapabilities(context.Context, int64, []byte) error {
	return nil
}

func (f *fakeMachineRepo) ListOwnedActiveMachineNames(context.Context, int64) ([]ports.OwnedMachineNameRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListInventoryChoicesForMachines(context.Context, []int64) ([]ports.RepoApprovalInventoryChoiceRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListIgnoredReposForMachines(context.Context, []int64) ([]ports.MachineIgnoredRepoRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListInstallationsCapsForMachines(context.Context, []int64) ([]ports.MachineInstallationCapsRow, error) {
	return nil, nil
}
