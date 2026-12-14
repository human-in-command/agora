package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var _ ports.MachineOverviewRepository = (*fakeMachineRepo)(nil)

func (f *fakeMachineRepo) ListOverviewMachines(context.Context, bool, int64) ([]ports.OverviewMachineRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListMachineInventoryChoices(context.Context, []int64) ([]ports.MachineInventoryChoiceRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListMachineIgnoredRepos(context.Context, []int64) ([]ports.MachineIgnoredRepoRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListOverviewToolAccountChoices(context.Context, bool, int64) ([]ports.OverviewToolAccountChoiceRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListOverviewQuotas(context.Context, bool, int64) ([]ports.OverviewQuotaRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListOverviewToolAccountAliases(context.Context, bool, int64) ([]ports.OverviewAccountAliasRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListOverviewToolAccounts(context.Context, bool, int64) ([]ports.OverviewToolAccountRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListMachineConfirmedRoots(context.Context, int64) ([]string, error) {
	return nil, nil
}

func (f *fakeMachineRepo) GetMachineTokenActivity(context.Context, int64) (ports.MachineTokenActivityRow, error) {
	return ports.MachineTokenActivityRow{}, nil
}

func (f *fakeMachineRepo) ListMachineOverviewInstallations(context.Context, int64) ([]ports.OverviewInstallationRow, error) {
	return nil, nil
}

func (f *fakeMachineRepo) ListMachineOpenSessions(context.Context, int64, string) ([]ports.OverviewMachineSessionRow, error) {
	return nil, nil
}
