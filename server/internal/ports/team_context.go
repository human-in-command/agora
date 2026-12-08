package ports

import (
	"context"
	"time"
)

// TeamContextSummary describes a team's identity and explicit work/personal context tags.
type TeamContextSummary struct {
	ID             int64
	OrganizationID int64
	Name           string
	ContextTags    []string
}

// TeamContextRepository manages explicit work/personal context tags on teams and resolves
// thread-to-team context tags behind a persistence port.
type TeamContextRepository interface {
	GetTeamContextSummary(ctx context.Context, teamID int64) (TeamContextSummary, error)
	UpdateTeamContextTags(ctx context.Context, teamID int64, actorUserID int64, tags []string, now time.Time) (TeamContextSummary, error)
	TeamContextTagsByIDs(ctx context.Context, teamIDs []int64) (map[int64][]string, error)
	ThreadTeamContextTags(ctx context.Context, threadIDs []int64) (map[int64][]string, error)
}
