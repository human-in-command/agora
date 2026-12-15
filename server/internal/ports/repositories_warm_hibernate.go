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
	HibernatedAt             *time.Time // deposit of the hibernated handoff this session was woken from; nil otherwise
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
}
