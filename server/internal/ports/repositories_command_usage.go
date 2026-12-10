package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// CommandUsageRepository keeps the totals of the commands agents run.
type CommandUsageRepository interface {
	// AddCommandUsage adds totals to a day. A session of another machine than
	// machineID is not followed: its uses are kept without an agent.
	AddCommandUsage(ctx context.Context, machineID int64, day time.Time, totals []domain.CommandUsageTotal) error
	QueryCommandUsage(ctx context.Context, days int, since time.Time) (domain.CommandUsageWindow, error)
}
