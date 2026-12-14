package ports

import (
	"context"
	"time"
)

// MachineOwnerTarget identifies an active machine and its owner for repo approval tracking.
type MachineOwnerTarget struct {
	MachineID   int64
	MachineName string
	OwnerUserID int64
}

// MachineInstallationCapsRow is an installation row with its raw capabilities JSONB payload.
type MachineInstallationCapsRow struct {
	ID           int64
	MachineID    int64
	Tool         string
	Capabilities []byte
	MeasuredAt   *time.Time
}

// OwnedMachineNameRow holds the ID and name of an active owned machine.
type OwnedMachineNameRow struct {
	ID   int64
	Name string
}

// RepoApprovalInventoryChoiceRow is an inventory_choices row including its decision timestamp.
type RepoApprovalInventoryChoiceRow struct {
	MachineID int64
	Kind      string
	Key       string
	State     string
	DecidedAt time.Time
}

// RepoApprovalRepository manages machine, installation, and inventory queries
// required to record repository approval refusals and list unapproved repositories.
type RepoApprovalRepository interface {
	GetMachineOwnerUserID(ctx context.Context, machineID int64) (int64, error)
	FindActiveMachineForApproval(ctx context.Context, ownerUserID int64, machineName string, fallbackMachineID int64) (MachineOwnerTarget, error)
	GetRepositoryInventoryChoiceState(ctx context.Context, machineID int64, canonicalKey string) (string, error)
	ListIgnoredRepoKeysForMachine(ctx context.Context, machineID int64) ([]string, error)
	FindInstallationForRepoApproval(ctx context.Context, machineID int64, tool string) (MachineInstallationCapsRow, error)
	UpdateInstallationCapabilities(ctx context.Context, installationID int64, rawCaps []byte) error
	ListOwnedActiveMachineNames(ctx context.Context, ownerUserID int64) ([]OwnedMachineNameRow, error)
	ListInventoryChoicesForMachines(ctx context.Context, machineIDs []int64) ([]RepoApprovalInventoryChoiceRow, error)
	ListIgnoredReposForMachines(ctx context.Context, machineIDs []int64) ([]MachineIgnoredRepoRow, error)
	ListInstallationsCapsForMachines(ctx context.Context, machineIDs []int64) ([]MachineInstallationCapsRow, error)
}
