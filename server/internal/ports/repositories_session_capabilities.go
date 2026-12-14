package ports

import (
	"context"
	"time"
)

// SessionCapabilitiesRow holds the session, agent, machine, installation, and
// metrics fields needed to build a session's effective capability snapshot.
type SessionCapabilitiesRow struct {
	SessionID           int64
	Code                string
	AgentName           string
	AgentType           string
	MachineID           int64
	MachineName         string
	OwnerUserID         int64
	WakeMode            string
	StartedAt           time.Time
	LastSeenAt          time.Time
	EndedAt             *time.Time
	ToolAccountID       *int64
	Model               *string
	Reasoning           *string
	CapabilitiesRaw     []byte
	Deliverer           *string
	ContextUsed         *int
	ContextMax          *int
	TokensInput         *int64
	TokensOutput        *int64
	TokensCacheRead     *int64
	TokensCacheWrite    *int64
	TokensRequestCount  *int
	TokensAt            *time.Time
	MetricNature        *string
	MetricState         *string
	MetricReason        *string
	MeasuredAt          *time.Time
	MeasuredFor         *time.Time
	MachineCapsRaw      []byte
	InstallationCapsRaw []byte
}

// SessionToolAccountSummary holds the resolved tool account metadata and
// declared capabilities for a session.
type SessionToolAccountSummary struct {
	ID              int64
	Provider        string
	Label           string
	CapabilitiesRaw []byte
}

// InstallationDeclaredModelsRow holds the raw models JSON declared by an
// installation on a machine.
type InstallationDeclaredModelsRow struct {
	Tool      string
	ModelsRaw []byte
}

// SessionQuotaRow holds a single quota window measurement for a tool account.
type SessionQuotaRow struct {
	Scope       string
	WindowName  string
	Utilization *float64
	ResetsAt    *time.Time
	MeasuredAt  time.Time
}

// SessionLaunchedActionRow holds a spawn/launch action initiated by a session.
type SessionLaunchedActionRow struct {
	ActionID        int64
	TargetSessionID *int64
	TargetCode      *string
	TargetRole      *string
	ThreadID        *int64
	ThreadSubject   *string
	RequestedAt     time.Time
	LastActivityAt  *time.Time
}

// SessionCapabilitiesRepository loads the durable state required to assemble
// a session's capability, metrics, quota, and launched-session snapshot.
type SessionCapabilitiesRepository interface {
	GetSessionCapabilitiesRow(ctx context.Context, sessionID int64) (SessionCapabilitiesRow, error)
	ResolveSessionToolAccount(ctx context.Context, toolAccountID *int64, ownerUserID int64, provider string) (SessionToolAccountSummary, bool, error)
	ListInstallationDeclaredModelsRaw(ctx context.Context, machineID int64) ([]InstallationDeclaredModelsRow, error)
	ListToolAccountQuotas(ctx context.Context, toolAccountID int64) ([]SessionQuotaRow, error)
	ListSessionLaunchedActions(ctx context.Context, sessionID int64) ([]SessionLaunchedActionRow, error)
}
