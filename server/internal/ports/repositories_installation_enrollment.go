package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// InstallationCodeRecord holds the durable state of an installation code row.
type InstallationCodeRecord struct {
	ID          int64
	OwnerUserID *int64
	MachineID   *int64
	CreatedAt   time.Time
	ExpiresAt   time.Time
	UsedAt      *time.Time
}

// InstallationBoundMachine describes a machine explicitly linked to an installation code.
type InstallationBoundMachine struct {
	ID          int64
	Name        string
	IsInterface bool
	IsOperator  bool
	Return      domain.MachineReturn
}

// InstallationUnboundMachine describes an existing non-interface machine matched by owner and name.
type InstallationUnboundMachine struct {
	ID         int64
	RetiredAt  *time.Time
	IsOperator bool
}

// ConnectorSelfRevokeMachine holds the kind and interface flag needed for self-revocation checks.
type ConnectorSelfRevokeMachine struct {
	Kind        string
	IsInterface bool
}

// InstallationEnrollmentRepository manages installation code verification,
// installation enrollment, and connector self-revocation persistence.
type InstallationEnrollmentRepository interface {
	GetInstallationCodeByHash(ctx context.Context, codeHash string) (InstallationCodeRecord, error)
	LockInstallationCodeByHash(ctx context.Context, codeHash string) (InstallationCodeRecord, error)
	GetBoundMachineReturnInfo(ctx context.Context, machineID int64) (InstallationBoundMachine, error)
	IsOwnerOperatorMachineName(ctx context.Context, ownerUserID int64, name string) (bool, error)
	FindRetiredMachineMergedTarget(ctx context.Context, ownerUserID int64, name string) (mergedInto string, found bool, err error)
	CountActiveTokensForOwnerMachineName(ctx context.Context, ownerUserID int64, name string) (int, error)
	GetBoundMachineForEnroll(ctx context.Context, machineID int64) (InstallationBoundMachine, error)
	HasInterfaceMachineNameCollision(ctx context.Context, name string) (bool, error)
	FindUnboundMachineForEnroll(ctx context.Context, ownerUserID *int64, name string) (InstallationUnboundMachine, error)
	CreateEnrolledMachine(ctx context.Context, ownerUserID *int64, name string, now time.Time) (int64, error)
	RevokeActiveMachineTokensCount(ctx context.Context, machineID int64, revokedBy, reason string, now time.Time) (int64, error)
	InsertEnrollmentMachineToken(ctx context.Context, machineID int64, tokenHash string, issuedAt time.Time) (int64, error)
	MarkInstallationCodeUsed(ctx context.Context, codeID int64, usedAt time.Time, machineName, usedIP string, tokenID int64) error
	GetMachineKindAndInterface(ctx context.Context, machineID int64) (ConnectorSelfRevokeMachine, error)
}
