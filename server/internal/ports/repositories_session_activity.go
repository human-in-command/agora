package ports

import (
	"context"
	"time"
)

// ActivitySessionRow holds the active session, agent, machine, and latest
// token metrics fields needed by the live activity endpoint.
type ActivitySessionRow struct {
	MachineName        string
	OwnerUserID        int64
	SessionID          int64
	Code               string
	Role               string
	AgentName          string
	AgentType          string
	Repo               string
	CapabilitiesRaw    []byte
	TokensInput        *int64
	TokensOutput       *int64
	TokensCacheRead    *int64
	TokensCacheWrite   *int64
	TokensRequestCount *int
	TokensAt           *time.Time
}

// ActivityHourSummary holds aggregated working seconds and token/request
// counts over the trailing hour for a single session.
type ActivityHourSummary struct {
	WorkingSeconds   int
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Requests         int
}

// ActivityMinuteRow holds one minute-bucket row joined with session, agent,
// and machine metadata for the activity history endpoint.
type ActivityMinuteRow struct {
	SessionID        int64
	Minute           time.Time
	WorkingSeconds   int
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Requests         int
	Code             string
	Role             string
	Ended            bool
	AgentName        string
	AgentType        string
	MachineName      string
}

// SessionActivityRepository loads the durable state required to assemble
// live session activity and historical minute-bucketed activity views.
type SessionActivityRepository interface {
	ListVisibleActivitySessions(ctx context.Context, platformAdmin bool, viewerUserID int64, machineFilter string) ([]ActivitySessionRow, error)
	ListSessionLastMessages(ctx context.Context, sessionIDs []int64, platformAdmin bool, viewerUserID int64) (map[int64]time.Time, error)
	SumSessionActivityMinutesSince(ctx context.Context, sessionIDs []int64, since time.Time) (map[int64]ActivityHourSummary, error)
	ListActivityHistoryMinutes(ctx context.Context, start, end time.Time, viewerUserID int64, machineFilter string) ([]ActivityMinuteRow, error)
}
