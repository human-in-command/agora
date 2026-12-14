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

// ServedWelcomeRow holds the persisted welcome sheet delivered to a session at startup.
type ServedWelcomeRow struct {
	SessionID     int64
	Tool          string
	Source        string
	Body          string
	Characters    int
	Bytes         int
	MaxCharacters int
	MaxBytes      int
	IsShort       bool
	ServedAt      time.Time
}

// SessionSupportRepository provides read queries supporting guest message enrichment,
// tool outage banners, requested launch levels, thread candidate listings, and served welcomes.
type SessionSupportRepository interface {
	ListGuestMessageMeta(ctx context.Context, messageIDs []int64) ([]GuestMessageMetaRow, error)
	ListActiveToolOutages(ctx context.Context, machineIDs []int64) ([]ActiveToolOutageRow, error)
	ListSessionSpawnParameters(ctx context.Context, sessionIDs []int64) ([]SessionLaunchParamsRow, error)
	ListCandidateOpenSessions(ctx context.Context, ownerUserID, threadID int64) ([]CandidateOpenSessionRow, error)
	ListCandidateIdleAgents(ctx context.Context, ownerUserID, threadID int64) ([]CandidateIdleAgentRow, error)
	GetSessionOwnerUserID(ctx context.Context, sessionID int64) (int64, error)
	GetServedWelcome(ctx context.Context, sessionID int64) (ServedWelcomeRow, error)
	GetUserDisplayName(ctx context.Context, userID int64) (string, error)
}
