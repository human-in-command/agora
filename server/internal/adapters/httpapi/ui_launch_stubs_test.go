package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UILaunchRepository = (*fakeUIRepo)(nil)
	_ ports.UILaunchRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return nil, nil
}

func (s *stubUIRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return nil, nil
}

func (s *stubUIRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return nil, nil
}
func (s *stubUIRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (s *stubUIRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}


