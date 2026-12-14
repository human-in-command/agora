package ports

import (
	"context"
	"time"
)

// PulseAgentRow holds the agent and owning machine metadata needed by the
// pulse endpoint.
type PulseAgentRow struct {
	ID          int64
	MachineID   int64
	OwnerUserID int64
	Name        string
	Machine     string
	MachineKind string
	AgentType   string
	Repo        string
	CreatedAt   time.Time
	LastSeenAt  time.Time
	Handle      string
}

// PulseAgentThreadPair links an agent to a visible thread participation.
type PulseAgentThreadPair struct {
	AgentID  int64
	ThreadID int64
}

// PulseAgentSessionPair links an agent to an ended session visible to the actor.
type PulseAgentSessionPair struct {
	AgentID   int64
	SessionID int64
}

// PulseOpenSessionRow holds an open session row with deliverer and metric
// fields needed by the pulse endpoint.
type PulseOpenSessionRow struct {
	AgentID           int64
	SessionID         int64
	Code              string
	Role              string
	Adapter           string
	SessionKey        string
	StartedAt         time.Time
	LastSeenAt        time.Time
	WakeMode          string
	Deliverer         *string
	HeartbeatAt       *time.Time
	PID               *int
	CWD               *string
	DeliveryBlocked   *string
	DeliveryBlockedAt *time.Time
	Model             *string
	ToolAccountID     *int64
	AccountProvider   string
	AccountLabel      string
	ContextUsed       *int
	ContextMax        *int
	MetricNature      *string
	MetricState       *string
	MetricReason      *string
	MetricMeasuredAt  *time.Time
	MetricMeasuredFor *time.Time
	Hibernated        bool
	HandoffState      string
}

// SessionPulseRepository loads the durable agent, thread-link, ended-session,
// and open-session state required by the pulse endpoint.
type SessionPulseRepository interface {
	ListPulseAgents(ctx context.Context, platformAdmin bool, userID int64) ([]PulseAgentRow, error)
	ListPulseAgentThreadPairs(ctx context.Context, agentIDs []int64, platformAdmin bool, userID int64) ([]PulseAgentThreadPair, error)
	ListPulseEndedSessionPairs(ctx context.Context, agentIDs []int64, platformAdmin bool, userID int64) ([]PulseAgentSessionPair, error)
	ListPulseOpenSessions(ctx context.Context, agentIDs []int64, platformAdmin bool, userID int64) ([]PulseOpenSessionRow, error)
}
