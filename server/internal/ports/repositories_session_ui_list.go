package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// UISessionListRow holds the durable session, agent, machine, deliverer,
// metric, and latest handoff fields needed by the UI sessions list endpoint.
type UISessionListRow struct {
	ID               int64
	AgentID          int64
	MachineID        int64
	Code             string
	Role             string
	Agent            string
	Handle           string
	Machine          string
	AgentType        string
	Repo             string
	CWD              string
	StartedAt        time.Time
	EndedAt          *time.Time
	EndReason        *string
	LastSeenAt       time.Time
	Model            *string
	Reasoning        *string
	ToolAccountID    *int64
	AccountProvider  string
	AccountLabel     string
	BillingTier      domain.BillingTier
	DelivBlocked     *string
	AutoExcl         bool
	Deliverer        *string
	HeartbeatAt      *time.Time
	Caps             []byte
	InstCaps         []byte
	CtxUsed          *int
	CtxMax           *int
	TokensInput      *int64
	TokensOutput     *int64
	TokensCacheRead  *int64
	TokensCacheWrite *int64
	TokensRequests   *int
	MNature          *string
	MState           *string
	MReason          *string
	MMeasuredAt      *time.Time
	MMeasuredFor     *time.Time
	HandoffID        *int64
	HandoffState     *string
	HandoffHasNote   *bool
	HandoffTrigger   *string
	HandoffReason    *string
}

// AgentThreadParticipationRow links an agent (and optionally a specific session)
// to a thread participation.
type AgentThreadParticipationRow struct {
	AgentID   int64
	ThreadID  int64
	Subject   string
	State     string
	SessionID *int64
}

// SessionOpenActionRow holds an unfinished action targeting a session.
type SessionOpenActionRow struct {
	TargetSessionID int64
	ID              int64
	Type            string
	State           string
	Parameters      []byte
	RequestedAt     time.Time
}

// SessionTakeoverRow links a successor session to the previous session it took over.
type SessionTakeoverRow struct {
	SuccessorSessionID int64
	PrevID             int64
	PrevCode           string
	PrevName           string
}

// SessionUIListRepository loads the durable session, thread participation,
// message activity, open action, and takeover/spawn lineage data required by
// the UI sessions list endpoint.
type SessionUIListRepository interface {
	ListUISessions(ctx context.Context, ownerUserID int64) ([]UISessionListRow, error)
	ListAgentThreadParticipations(ctx context.Context, agentIDs []int64) ([]AgentThreadParticipationRow, error)
	ListUISessionLastMessages(ctx context.Context, sessionIDs []int64) (map[int64]time.Time, error)
	ListOpenSessionActions(ctx context.Context, sessionIDs []int64) ([]SessionOpenActionRow, error)
	ListSessionTakeoverSources(ctx context.Context, sessionIDs []int64) ([]SessionTakeoverRow, error)
	ListSpawnedSessionIDs(ctx context.Context, sessionIDs []int64) (map[int64]bool, error)
}
