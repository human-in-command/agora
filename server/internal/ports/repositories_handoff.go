package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// HandoffRepository is an optional extension interface implemented by the
// PostgreSQL OrchestrationRepo and asserted from OrchestrationService.repo.
// Keeping it separate avoids breaking unrelated mocks of OrchestrationRepository.
type HandoffRepository interface {
	// Inventory and instruction enrichment.
	BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error)
	ListRecentThreadMessages(ctx context.Context, sessionID int64, threadIDs []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error)
	ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error)
	GetSessionLastSpawnAction(ctx context.Context, sessionID int64) (*domain.Action, error)
	GetSessionHandoffMetadata(ctx context.Context, sessionID int64) (model, reasoning string, installationID *int64, err error)

	// Handoff lifecycle transitions and predecessor termination tracking.
	AbandonHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error)
	SilentlyCancelPendingHandoffNotes(ctx context.Context, sessionID int64, reason string, now time.Time) (int64, error)
	UpdateHandoffParameters(ctx context.Context, handoffID int64, paramsJSON []byte) error
	SetHandoffEnd(ctx context.Context, handoffID int64, endMode string, endActionID *int64) error
	SetHandoffPendingEnd(ctx context.Context, handoffID int64, since time.Time) error
	TakePendingHandoffEnd(ctx context.Context, handoffID int64) (bool, error)
	GetPendingEndHandoffBySession(ctx context.Context, sessionID int64) (domain.Handoff, error)

	// Return / silent successor tracking and 30-minute AFTER_RETURN guard.
	GetHandoffReturnTimestamp(ctx context.Context, handoffID int64) (*time.Time, error)
	GetSuccessorRecentReturn(ctx context.Context, sessionID int64) (returnedAt *time.Time, doneAt *time.Time, err error)
	ListSilentDoneHandoffsByOwner(ctx context.Context, ownerUserID int64, cutoff time.Time) ([]domain.Handoff, error)
}
