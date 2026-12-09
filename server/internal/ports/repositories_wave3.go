package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// SecretReceiptRepository records acknowledged deliveries of entrusted
// secrets. It is optional on OrchestrationRepository so narrow test doubles
// keep compiling.
type SecretReceiptRepository interface {
	// MarkSecretsReceivedUpTo marks every pending secret message up to msgCursor
	// as received by the session and erases the clear text of each secret whose
	// recipients have all received it. It returns the IDs erased.
	MarkSecretsReceivedUpTo(ctx context.Context, sessionID, msgCursor int64, now time.Time) ([]int64, error)
}

// PermissionWaitCard is an open permission wait card with the identity of its
// session, for the owner-facing views.
type PermissionWaitCard struct {
	ID          int64
	SessionID   int64
	Key         string // start of the blockage (RFC 3339 UTC)
	Tool        string
	Description string
	Seen        bool
	RequestedAt time.Time
	Handle      string
	AgentType   string
	Repo        string
	Machine     string
	SessionCode string
	SessionRole string
}

// PermissionWaitRepository stores permission wait cards in the actions table.
// It is optional on OrchestrationRepository.
type PermissionWaitRepository interface {
	// LockSessionRow serializes concurrent activity reports of one session so
	// that two reports never create two cards for the same blockage.
	LockSessionRow(ctx context.Context, sessionID int64) error
	ListOpenPermissionWaits(ctx context.Context, sessionID int64) ([]domain.OpenPermissionWait, error)
	PermissionWaitExistsForKey(ctx context.Context, sessionID int64, key string) (bool, error)
	CreatePermissionWait(ctx context.Context, sessionID int64, key string, perm *domain.PermissionBlock, now time.Time) (int64, error)
	SetPermissionWaitDescription(ctx context.Context, id int64, perm *domain.PermissionBlock) error
	// ClosePermissionWait closes an open card, erasing its description.
	ClosePermissionWait(ctx context.Context, id int64, state string, result map[string]any, now time.Time) (bool, error)
	// ClosePermissionWaitsOfEndedSessions closes the open cards whose session
	// has ended and returns their IDs.
	ClosePermissionWaitsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error)
	// ListOpenPermissionWaitCards returns the open cards (seen or not) of the
	// sessions owned by the user, oldest wait first. Ended sessions are skipped.
	ListOpenPermissionWaitCards(ctx context.Context, ownerUserID int64) ([]PermissionWaitCard, error)
}

// SweptPermissionRequest is a permission request the sweeper has just closed.
type SweptPermissionRequest struct {
	ID        int64
	RequestID string
	MachineID int64
	SessionID int64
	State     string
}

// WorkerPermissionSweeper closes permission wait cards and permission requests
// that can no longer be answered. It is optional on WorkerRepository.
type WorkerPermissionSweeper interface {
	ClosePermissionWaitsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error)
	SweepPermissionRequests(ctx context.Context, now time.Time) ([]SweptPermissionRequest, error)
}

// PermissionRequestLifecycleRepository covers the permission request lifecycle
// beyond the human answer: closing on activity, sweeping, delivery marking. It
// is optional on OrchestrationRepository.
type PermissionRequestLifecycleRepository interface {
	ListOpenPermissionRequestsForSession(ctx context.Context, sessionID int64) ([]domain.PermissionRequest, error)
	// MarkPermissionRequestDelivered records, once, that the decision reached the connector.
	MarkPermissionRequestDelivered(ctx context.Context, requestID string, now time.Time) (bool, error)
}

// ConnectorDeliveryParityRepository extends OrchestrationRepository with
// connector delivery parity helpers (blockage-only updates for non-listening
// streams, future-cursor bounds, and ended-session successor lookup).
type ConnectorDeliveryParityRepository interface {
	UpdateDeliveryBlockageOnly(ctx context.Context, sessionID int64, blocked string, now time.Time) error
	GetMaxDeliveryIDs(ctx context.Context) (maxMsgID int64, maxBCID int64, err error)
	GetSessionSuccessorID(ctx context.Context, sessionID int64) (*int64, error)
	// HasOtherDeliveryClaimSince reports whether the connector of the machine
	// claimed, after since, an open session that is not in known.
	HasOtherDeliveryClaimSince(ctx context.Context, machineID int64, since time.Time, known []int64) (bool, error)
}

// CompactionLifecycleRepository supports auto-observing manual compaction completion
// when a session's measured context drops by more than half.
type CompactionLifecycleRepository interface {
	GetSessionContextUsed(ctx context.Context, sessionID int64) (*int, error)
	CompleteOpenCompactionsForSession(ctx context.Context, sessionID int64, contextBefore, contextAfter int, now time.Time) ([]int64, error)
}

// WorkerCompactionSweeper cancels open manual compaction actions whose target
// session has ended.
type WorkerCompactionSweeper interface {
	CancelCompactionsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error)
}
