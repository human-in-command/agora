package ports

import (
	"context"
	"time"
)

// GuestMessageMetaRow holds message authorship and event metadata for guest views.
type GuestMessageMetaRow struct {
	ID              int64
	Kind            string
	ReplyTo         *int64
	Event           *string
	EventData       []byte
	AgentType       string
	AgentName       string
	UserDisplayName string
}

// ActiveToolOutageRow holds an active disconnected tool record joined with its machine name.
type ActiveToolOutageRow struct {
	MachineID   int64
	Tool        string
	Since       *time.Time
	UpdatedAt   time.Time
	MachineName string
}

// SessionLaunchParamsRow holds the raw spawn action parameters for a session.
type SessionLaunchParamsRow struct {
	SessionID  int64
	Parameters []byte
}

// CandidateOpenSessionRow holds an open session eligible as a thread candidate.
type CandidateOpenSessionRow struct {
	ID          int64
	Code        string
	Role        string
	AgentName   string
	MachineName string
	AgentType   string
	Repo        string
	Model       *string
	Deliverer   *string
	HeartbeatAt *time.Time
}

// CandidateIdleAgentRow holds a non-human agent with no open session eligible as a thread candidate.
type CandidateIdleAgentRow struct {
	AgentName   string
	MachineID   int64
	MachineName string
	AgentType   string
	Repo        string
	LastSeenAt  time.Time
}

// SessionSupportRepository provides read queries supporting guest message enrichment,
// tool outage banners, requested launch levels, and thread candidate listings.
type SessionSupportRepository interface {
	ListGuestMessageMeta(ctx context.Context, messageIDs []int64) ([]GuestMessageMetaRow, error)
	ListActiveToolOutages(ctx context.Context, machineIDs []int64) ([]ActiveToolOutageRow, error)
	ListSessionSpawnParameters(ctx context.Context, sessionIDs []int64) ([]SessionLaunchParamsRow, error)
	ListCandidateOpenSessions(ctx context.Context, ownerUserID, threadID int64) ([]CandidateOpenSessionRow, error)
	ListCandidateIdleAgents(ctx context.Context, ownerUserID, threadID int64) ([]CandidateIdleAgentRow, error)
}
