package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// IncidentRepository persists and queries connector/hook telemetry incidents.
type IncidentRepository interface {
	SessionScopedIncidentRepository
	InsertIncidents(ctx context.Context, incidents []domain.ConnectorIncident) ([]domain.ConnectorIncident, error)
	ListIncidents(ctx context.Context, filter domain.IncidentFilter) ([]domain.ConnectorIncident, error)
	CountRecentSessionIncidents(ctx context.Context, since time.Time, kinds []string) ([]domain.SessionIncidentCount, error)
	HasRecentStuckAlert(ctx context.Context, sessionCode, reason string, since time.Time) (bool, error)
}

// SessionScopedIncidentRepository is an optional extension of IncidentRepository
// that atomically enforces at-most-one incident per (session_code, kind).
type SessionScopedIncidentRepository interface {
	InsertIncidentIfAbsentForSession(ctx context.Context, inc domain.ConnectorIncident) (*domain.ConnectorIncident, bool, error)
}

// IncidentMetrics records Prometheus counters for connector incidents and stuck sessions.
type IncidentMetrics interface {
	IncConnectorIncident(kind, severity string)
	IncStuckSession(reason string)
}
