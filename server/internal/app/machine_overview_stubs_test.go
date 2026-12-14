package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.MachineOverviewRepository = (*lot1aMachineRepo)(nil)
	_ ports.MachineOverviewRepository = (*spawnCatalogTestMachineRepo)(nil)
)

// --- *lot1aMachineRepo ---

func (r *lot1aMachineRepo) ListOverviewMachines(context.Context, bool, int64) ([]ports.OverviewMachineRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListMachineInventoryChoices(context.Context, []int64) ([]ports.MachineInventoryChoiceRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListMachineIgnoredRepos(context.Context, []int64) ([]ports.MachineIgnoredRepoRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListOverviewToolAccountChoices(context.Context, bool, int64) ([]ports.OverviewToolAccountChoiceRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListOverviewQuotas(context.Context, bool, int64) ([]ports.OverviewQuotaRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListOverviewToolAccountAliases(context.Context, bool, int64) ([]ports.OverviewAccountAliasRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListOverviewToolAccounts(context.Context, bool, int64) ([]ports.OverviewToolAccountRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListMachineConfirmedRoots(context.Context, int64) ([]string, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) GetMachineTokenActivity(context.Context, int64) (ports.MachineTokenActivityRow, error) {
	return ports.MachineTokenActivityRow{}, nil
}

func (r *lot1aMachineRepo) ListMachineOverviewInstallations(context.Context, int64) ([]ports.OverviewInstallationRow, error) {
	return nil, nil
}

func (r *lot1aMachineRepo) ListMachineOpenSessions(context.Context, int64, string) ([]ports.OverviewMachineSessionRow, error) {
	return nil, nil
}

// --- *spawnCatalogTestMachineRepo ---

func (r *spawnCatalogTestMachineRepo) ListOverviewMachines(context.Context, bool, int64) ([]ports.OverviewMachineRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListMachineInventoryChoices(context.Context, []int64) ([]ports.MachineInventoryChoiceRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListMachineIgnoredRepos(context.Context, []int64) ([]ports.MachineIgnoredRepoRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListOverviewToolAccountChoices(context.Context, bool, int64) ([]ports.OverviewToolAccountChoiceRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListOverviewQuotas(context.Context, bool, int64) ([]ports.OverviewQuotaRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListOverviewToolAccountAliases(context.Context, bool, int64) ([]ports.OverviewAccountAliasRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListOverviewToolAccounts(context.Context, bool, int64) ([]ports.OverviewToolAccountRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListMachineConfirmedRoots(context.Context, int64) ([]string, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) GetMachineTokenActivity(context.Context, int64) (ports.MachineTokenActivityRow, error) {
	return ports.MachineTokenActivityRow{}, nil
}

func (r *spawnCatalogTestMachineRepo) ListMachineOverviewInstallations(context.Context, int64) ([]ports.OverviewInstallationRow, error) {
	return nil, nil
}

func (r *spawnCatalogTestMachineRepo) ListMachineOpenSessions(context.Context, int64, string) ([]ports.OverviewMachineSessionRow, error) {
	return nil, nil
}
