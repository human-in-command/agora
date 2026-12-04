package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// MachineService provides machine directory queries for agents and operators.
type MachineService struct {
	machines ports.MachineRepository
}

// NewMachineService wires a MachineService with its repository.
func NewMachineService(machines ports.MachineRepository) *MachineService {
	return &MachineService{machines: machines}
}

// ListMachines returns active machines visible to the authenticated actor.
func (s *MachineService) ListMachines(ctx context.Context, actor domain.Actor, includeRetired bool) ([]domain.Machine, error) {
	if !actor.IsAuthenticated() {
		return nil, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required to list machines.",
			"Provide a valid machine token or interface session.",
		)
	}
	ownerFilter := actor.UserID
	if actor.CanAdmin() {
		ownerFilter = 0
	}
	return s.machines.ListMachines(ctx, ownerFilter, includeRetired)
}

// ListAdminMachines returns the full machine inventory for platform operators.
func (s *MachineService) ListAdminMachines(ctx context.Context, actor domain.Actor, includeRetired bool) ([]domain.Machine, error) {
	if !actor.CanAdmin() {
		return nil, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Operator privileges are required to access admin machine management.",
			"Authenticate as a platform operator and retry.",
		)
	}
	return s.machines.ListMachines(ctx, 0, includeRetired)
}
