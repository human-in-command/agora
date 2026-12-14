package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIAvailabilitiesWriteRepository = (*fakeUIRepo)(nil)
	_ ports.UIAvailabilitiesWriteRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, nil
}
func (s *stubUIRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (s *stubUIRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, nil
}
func (s *stubUIRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, nil
}
func (s *stubUIRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (s *stubUIRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (s *stubUIRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (s *stubUIRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (s *stubUIRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}
