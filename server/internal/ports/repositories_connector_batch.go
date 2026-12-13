package ports

import (
	"context"

	"agora/server/internal/domain"
)

// ConnectorSessionGuard is the minimal session state a connector batch needs to
// accept or refuse an item: existence, owning machine, ended state and the
// previously recorded context_used (for compaction detection).
type ConnectorSessionGuard struct {
	SessionID   int64
	MachineID   int64
	Ended       bool
	ContextUsed *int
	Model       string
	Reasoning   string
}

// ConnectorBatchRepository is the set-based persistence used by the connector
// metrics and activity routes: one statement per batch instead of one per
// session. Callers fall back to the per-session methods when a repository does
// not implement it. Batches must not contain the same session twice.
type ConnectorBatchRepository interface {
	// GetConnectorSessionGuards returns one guard per existing session ID;
	// unknown IDs are absent from the map.
	GetConnectorSessionGuards(ctx context.Context, sessionIDs []int64) (map[int64]ConnectorSessionGuard, error)
	UpsertSessionMetricsBatch(ctx context.Context, recs []domain.SessionMetricRecord) error
	UpsertActivityMinutesBatch(ctx context.Context, recs []domain.ActivityMinuteRecord) error
}
