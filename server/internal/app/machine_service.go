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

// ValidateSelfRevoke verifies that the caller is an enrolled non-operator,
// non-interface machine of kind "machine" allowed to revoke its own token.
func ValidateSelfRevoke(actor domain.Actor, kind string, isOperator, isInterface bool) error {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only a machine token can revoke itself.",
			"Authenticate with a machine X-Agora-Token or revoke from the web interface.",
		)
	}
	if actor.MachineIsOperator || isOperator {
		return domain.Forbidden(
			apiv3.CodeAccessDenied,
			"An operator token cannot revoke itself.",
			"Revoke operator credentials from the administration interface.",
		)
	}
	if actor.MachineIsInterface || isInterface {
		return domain.Forbidden(
			apiv3.CodeAccessDenied,
			"An interface machine cannot revoke itself.",
			"Manage interface sessions from the web interface.",
		)
	}
	if kind != "machine" {
		return domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only a machine token can revoke itself; application tokens must be revoked by an operator.",
			"Revoke the application token from the Machines view.",
		)
	}
	return nil
}
