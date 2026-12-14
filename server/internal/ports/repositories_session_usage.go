package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// UsageSessionRow holds the aggregated session, agent, machine, context, and
// token counter fields needed to assemble the UI usage screen.
type UsageSessionRow struct {
	ID          int64
	Role        string
	Agent       string
	AgentType   string
	Machine     string
	Repo        string
	Adapter     string
	Model       *string
	Reasoning   *string
	StartedAt   time.Time
	EndedAt     *time.Time
	ContextUsed *int
	ContextMax  *int
	InTok       int64
	OutTok      int64
	CRTok       int64
	CWTok       int64
	Requests    int64
}

// SessionSpawnActionRow holds raw spawn action metadata used to attribute
// launcher, origin thread, and requested reasoning level to a session.
type SessionSpawnActionRow struct {
	ResultRaw       []byte
	RequesterHandle string
	OriginThreadID  *int64
	ParametersRaw   []byte
}

// SessionUsageRepository loads the durable state required by the UI usage
// endpoint.
type SessionUsageRepository interface {
	ListOwnerRepoColors(ctx context.Context, ownerUserID int64) (map[string]int, error)
	ListUsageSessions(ctx context.Context, ownerUserID int64, since time.Time) ([]UsageSessionRow, error)
	ListSessionSpawnActions(ctx context.Context, sessionIDs []int64) ([]SessionSpawnActionRow, error)
	ListThreadSubjectsByIDs(ctx context.Context, threadIDs []int64) (map[int64]string, error)
	GetOldestActivityMinute(ctx context.Context) (*time.Time, error)
	ListUsageMinuteSamples(ctx context.Context, sessionIDs []int64, since time.Time, stepSeconds float64, maxBar int64) (map[int64][]domain.UsageMinuteSample, error)
}
