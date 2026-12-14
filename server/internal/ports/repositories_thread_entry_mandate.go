package ports

import (
	"context"
	"time"
)

// ThreadEntryMeta holds thread metadata needed to evaluate a join request.
type ThreadEntryMeta struct {
	State            string
	Access           string
	Scope            string
	OwnerUserID      *int64
	TeamID           *int64
	CreatedBy        int64
	CreatedSessionID *int64
}

// ThreadCreatorInfo holds the identity of a thread creator agent.
type ThreadCreatorInfo struct {
	AgentName   string
	MachineName string
	AgentType   string
}

// PendingEntryRequestRow holds one pending entry request with requester identity.
type PendingEntryRequestRow struct {
	ID          int64
	AgentID     int64
	SessionID   int64
	AgentName   string
	MachineName string
	SessionCode string
	SessionRole string
}

// ThreadMandateLockRow holds the locked thread state and participant status for
// taking a thread mandate inside a transaction.
type ThreadMandateLockRow struct {
	State         string
	OwnerUserID   *int64
	TeamID        *int64
	MandateMode   string
	PrevHolder    *int64
	PrevSession   *int64
	IsParticipant bool
}

// TakeThreadMandateTxParams holds the write parameters for TakeThreadMandateTx.
type TakeThreadMandateTxParams struct {
	ThreadID       int64
	ActorAgentID   int64
	ActorSessionID int64
	SpokeAt        time.Time
	Line           string
	DecisionText   string
	SysText        string
	EventDataJSON  []byte
	Now            time.Time
}

// ThreadEntryMandateRepository manages thread join requests and mandate transfers.
type ThreadEntryMandateRepository interface {
	GetThreadEntryMeta(ctx context.Context, threadID int64) (ThreadEntryMeta, error)
	IsNonGuestTeamMember(ctx context.Context, teamID, userID int64) (bool, error)
	IsSessionThreadParticipant(ctx context.Context, threadID, agentID, sessionID int64) (bool, error)
	CountRecentEntryRequests(ctx context.Context, threadID, sessionID int64, since time.Time) (int, error)
	CreateEntryRequest(ctx context.Context, threadID, agentID, sessionID int64, reason string, now time.Time) (int64, error)
	GetAgentIdentityByID(ctx context.Context, agentID int64) (ThreadCreatorInfo, error)
	IsSessionOpen(ctx context.Context, sessionID int64) (bool, error)
	InsertSignalBreadcrumb(ctx context.Context, toAgent, threadID int64, line string, fromAgent *int64, now time.Time, toSession *int64) error
	ListPendingEntryRequests(ctx context.Context, threadID int64) ([]PendingEntryRequestRow, error)
	DeleteEntryRequest(ctx context.Context, requestID int64) error
	TakeThreadMandateTx(ctx context.Context, p TakeThreadMandateTxParams, checkAllowed func(ThreadMandateLockRow) error) (int64, error)
}
