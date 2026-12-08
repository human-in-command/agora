package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// ConductRepository persists content-free conduct events and write refusals,
// resolves follow-up outcomes against prior reminders, and aggregates admin
// telemetry windows.
type ConductRepository interface {
	RecordConductEvent(ctx context.Context, ev domain.ConductEventRecord) error
	ResolveLatestSessionReminder(ctx context.Context, sessionID int64, rules []string, threadID *int64, since time.Time, followed domain.ConductEventRecord) error
	ResolveThreadReminders(ctx context.Context, threadID int64, rule string, since time.Time, followed domain.ConductEventRecord) error
	ResolveLatestAgentReminder(ctx context.Context, agentID int64, rule string, since time.Time, followed domain.ConductEventRecord) error
	RecordWriteRefusal(ctx context.Context, rec domain.WriteRefusalRecord) error
	QueryConductWindow(ctx context.Context, days int, since time.Time, maxAgents int) (domain.ConductWindowReport, error)
}
