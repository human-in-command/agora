package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// UsageSessionRow holds the aggregated session, agent, machine, context, and
// token counter fields needed to assemble the UI usage screen.
type UsageSessionRow struct {
	ID              int64
	Code            string
	Role            string
	Agent           string
	AgentType       string
	Machine         string
	Repo            string
	Adapter         string
	ToolAccountID   *int64
	AccountProvider string
	AccountLabel    string
	BillingTier     domain.BillingTier
	Model           *string
	Reasoning       *string
	StartedAt       time.Time
	EndedAt         *time.Time
	ContextUsed     *int
	ContextMax      *int
	ContextNature   *string
	InTok           int64
	OutTok          int64
	CRTok           int64
	CWTok           int64
	Requests        int64
	// RequestsReported: the session's tool sent a request counter (session_metrics).
	RequestsReported bool
}

// SessionSpawnActionRow holds raw spawn action metadata used to attribute
// launcher, origin thread, and requested reasoning level to a session.
type SessionSpawnActionRow struct {
	ResultRaw       []byte
	RequesterHandle string
	OriginThreadID  *int64
	ParametersRaw   []byte
}

// SessionMessageCounts tracks non-system messages posted by a session both
// inside the requested usage window and over the session's lifetime.
type SessionMessageCounts struct {
	InWindow int64
	Total    int64
}

// AccountUsageBucket aggregates real observed token/request/session volume.
type AccountUsageBucket struct {
	Tokens     int64 `json:"tokens"`
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Requests   int64 `json:"requests"`
	Sessions   int64 `json:"sessions"`
}

// AccountUsageSummary holds 24h and 7d real observed consumption plus 7 daily
// token buckets (oldest to newest) for sparklines on Subscriptions and ribbon.
type AccountUsageSummary struct {
	Last24h AccountUsageBucket
	Last7d  AccountUsageBucket
	Daily7d [7]int64
}

// OwnerAccountUsageSummary indexes account usage summaries by tool_account_id
// and by resolved provider (fallback for legacy sessions without tool_account_id).
type OwnerAccountUsageSummary struct {
	ByAccount  map[int64]AccountUsageSummary
	ByProvider map[string]AccountUsageSummary
}

// SessionUsageRepository loads the durable state required by the UI usage
// and quotas/subscriptions endpoints.
type SessionUsageRepository interface {
	ListOwnerRepoColors(ctx context.Context, ownerUserID int64) (map[string]int, error)
	ListUsageSessions(ctx context.Context, ownerUserID int64, since, until time.Time) ([]UsageSessionRow, error)
	ListSessionSpawnActions(ctx context.Context, sessionIDs []int64) ([]SessionSpawnActionRow, error)
	ListThreadSubjectsByIDs(ctx context.Context, threadIDs []int64) (map[int64]string, error)
	GetOldestActivityMinute(ctx context.Context) (*time.Time, error)
	ListUsageMinuteSamples(ctx context.Context, sessionIDs []int64, since, until time.Time, stepSeconds float64, maxBar int64) (map[int64][]domain.UsageMinuteSample, error)
	ListUsageCacheMinutes(ctx context.Context, sessionIDs []int64, since, until time.Time) (map[int64][]domain.UsageCacheMinute, error)
	ListSessionMessageCounts(ctx context.Context, sessionIDs []int64, since, until time.Time) (map[int64]SessionMessageCounts, error)
	ListOwnerQuotaHistoryInRange(ctx context.Context, ownerUserID int64, since, until time.Time) ([]domain.QuotaHistorySample, error)
	ListOwnerAccountUsageSummary(ctx context.Context, ownerUserID int64, now time.Time) (OwnerAccountUsageSummary, error)
}
