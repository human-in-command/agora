package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// WarmHibernateCandidateRow carries the durable state of an open session
// evaluated during RunWarmHibernateTick.
type WarmHibernateCandidateRow struct {
	SessionID                int64
	OwnerUserID              int64
	OwnerLogin               string
	MachineID                int64
	SessionEnded             bool
	AutoSuccessorExcluded    bool
	LaunchedByAgora          bool
	HasActiveHandoff         bool
	AlreadyRelayed           bool
	HasPendingTerminate      bool
	HasOpenThread            bool
	AbandonedHibernateCount  int
	LastAbandonedHibernateAt *time.Time
	StartedAt                time.Time
	LastMessageAt            *time.Time
	LastActivityMinute       *time.Time
	MetricNature             string
	ContextUsed              *int
	TokensRequestCount       *int
	ActivityCumulativeToks   int64
	Settings                 domain.WarmHibernateSettings
}

// WarmHibernateWorkerRepository is an optional extension on WorkerRepository
// used by RunWarmHibernateTick to load candidate sessions.
type WarmHibernateWorkerRepository interface {
	ListWarmHibernateCandidates(ctx context.Context) ([]WarmHibernateCandidateRow, error)
}

// WarmHibernateHandoffRepository is an optional extension on
// OrchestrationRepository used for warm hibernation note deposit and atomic
// on-demand wake transitions.
type WarmHibernateHandoffRepository interface {
	UpdateHandoffNoteAndHibernate(ctx context.Context, handoffID int64, noteText string, depositedAt time.Time) (domain.Handoff, error)
	ListHibernatedHandoffIDsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) ([]int64, error)
	ClaimHibernatedHandoffForLaunch(ctx context.Context, handoffID int64, dueAt time.Time) (domain.Handoff, error)
	SetHandoffLaunchAction(ctx context.Context, handoffID, actionID int64) (domain.Handoff, error)
	PostHandoffStageLines(ctx context.Context, predecessorSessionID int64, content string, eventData []byte, now time.Time) ([]domain.HandoffTransferredThread, error)
	// HibernatedHandoffExists reports whether the session sleeps in a hibernated
	// handoff, the only state a wake-up can take.
	HibernatedHandoffExists(ctx context.Context, sessionID int64) (bool, error)
	// AbandonHibernatedHandoff cancels a sleep: the handoff becomes abandoned with
	// the reason it was given, its note stays readable, and no later message wakes
	// the session. It reports false when there was no sleep to cancel — a wake-up
	// that claimed the row first wins, and the caller must not pretend otherwise.
	AbandonHibernatedHandoff(ctx context.Context, sessionID int64, reason string, now time.Time) (bool, error)
}
