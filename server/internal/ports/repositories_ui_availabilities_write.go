package ports

import (
	"context"
	"time"
)

// UIOwnedAgentRow identifies an agent owned by the operator.
type UIOwnedAgentRow struct {
	ID          int64
	Name        string
	MachineName string
}

// UIOpenAgentSessionRow represents an open session belonging to an agent.
type UIOpenAgentSessionRow struct {
	ID   int64
	Code string
	Role string
}

// UIAvailabilityMutationRow holds the mutable state of an active availability.
type UIAvailabilityMutationRow struct {
	AgentID          int64
	TeamID           int64
	Direction        string
	ExpiresAt        *time.Time
	LiaisonSessionID *int64
}

// UILiaisonLaunchContextRow holds agent, machine, team, and owner metadata for spawning a liaison session.
type UILiaisonLaunchContextRow struct {
	AgentName        string
	AgentType        string
	AgentRepo        string
	MachineName      string
	MachineRetiredAt *time.Time
	TeamName         string
	OrgName          string
	OwnerDisplayName string
}

// CreateAvailabilityTxParams holds parameters for creating an availability inside a transaction.
type CreateAvailabilityTxParams struct {
	ActorUserID      int64
	AgentID          int64
	AgentHandle      string
	TeamID           int64
	TeamName         string
	Direction        string
	ExpiresAt        *time.Time
	LiaisonMode      string
	LiaisonSessionID *int64
	Now              time.Time
}

// UpdateAvailabilityTxParams holds parameters for updating an availability inside a transaction.
type UpdateAvailabilityTxParams struct {
	ActorUserID      int64
	AvailabilityID   int64
	Direction        string
	ExpiresAt        *time.Time
	LiaisonMode      string
	LiaisonSessionID *int64
	Now              time.Time
}

// RevokeAvailabilityTxParams holds parameters for revoking an availability inside a transaction.
type RevokeAvailabilityTxParams struct {
	ActorUserID    int64
	AvailabilityID int64
	AgentID        int64
	TeamID         int64
	Now            time.Time
}

// UIAvailabilitiesWriteRepository provides persistence operations for UI availability mutations and machine launch scope.
type UIAvailabilitiesWriteRepository interface {
	ResolveOwnedAgentByID(ctx context.Context, userID, agentID int64) (UIOwnedAgentRow, error)
	ResolveOwnedAgentByHandle(ctx context.Context, userID int64, agentName, machineName string) (UIOwnedAgentRow, error)
	ListOpenSessionsForAgent(ctx context.Context, agentID int64) ([]UIOpenAgentSessionRow, error)
	IsLiaisonSessionConflicting(ctx context.Context, sessionID, exceptAvailabilityID int64) (bool, error)
	HasActiveAvailability(ctx context.Context, agentID, teamID int64) (bool, error)
	GetAvailabilityForMutation(ctx context.Context, userID, availabilityID int64) (UIAvailabilityMutationRow, error)
	GetLiaisonLaunchContext(ctx context.Context, userID, agentID, teamID int64) (UILiaisonLaunchContextRow, error)
	CreateAvailabilityTx(ctx context.Context, p CreateAvailabilityTxParams) (int64, error)
	UpdateAvailabilityTx(ctx context.Context, p UpdateAvailabilityTxParams) error
	RevokeAvailabilityTx(ctx context.Context, p RevokeAvailabilityTxParams) ([]int64, error)
	GetOpenSessionCode(ctx context.Context, sessionID int64) (string, bool, error)
	SetMachineLaunchesElsewhereTx(ctx context.Context, actorUserID, machineID int64, allow bool, now time.Time) (bool, error)
}
