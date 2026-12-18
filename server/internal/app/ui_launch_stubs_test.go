package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UILaunchRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UILaunchRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UILaunchRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UILaunchRepository = (*stubUIThreadSettingsRepo)(nil)
)

func (s *stubToolAccountUIRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return nil, nil
}
func (s *stubToolAccountUIRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return nil, nil
}
func (s *stubToolAccountUIRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return nil, nil
}
func (s *stubToolAccountUIRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (s *stubToolAccountUIRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}



func (s *stubMachineActionsUIRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return nil, nil
}
func (s *stubMachineActionsUIRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return nil, nil
}
func (s *stubMachineActionsUIRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return nil, nil
}
func (s *stubMachineActionsUIRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (s *stubMachineActionsUIRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}



func (s *stubUIOperationsRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return nil, nil
}
func (s *stubUIOperationsRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return nil, nil
}
func (s *stubUIOperationsRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return nil, nil
}
func (s *stubUIOperationsRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (s *stubUIOperationsRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}



func (s *stubUIThreadSettingsRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return nil, nil
}
func (s *stubUIThreadSettingsRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return nil, nil
}
func (s *stubUIThreadSettingsRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return nil, nil
}
func (s *stubUIThreadSettingsRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (s *stubUIThreadSettingsRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}


