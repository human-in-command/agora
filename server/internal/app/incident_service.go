package app

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// IncidentService validates, normalizes, persists, logs, and meters connector incidents.
type IncidentService struct {
	repo    ports.IncidentRepository
	clock   ports.Clock
	logger  *slog.Logger
	metrics ports.IncidentMetrics
}

// NewIncidentService creates an IncidentService with its dependencies.
func NewIncidentService(
	repo ports.IncidentRepository,
	clk ports.Clock,
	logger *slog.Logger,
	metrics ports.IncidentMetrics,
) *IncidentService {
	if clk == nil {
		clk = ports.RealClock{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &IncidentService{
		repo:    repo,
		clock:   clk,
		logger:  logger,
		metrics: metrics,
	}
}

// Ingest normalizes and persists a batch of connector incidents, emits structured logs,
// and increments Prometheus counters.
func (s *IncidentService) Ingest(ctx context.Context, actor domain.Actor, inputs []domain.ConnectorIncident) ([]domain.ConnectorIncident, error) {
	if len(inputs) == 0 {
		return []domain.ConnectorIncident{}, nil
	}
	if len(inputs) > domain.MaxIncidentBatchSize {
		inputs = inputs[:domain.MaxIncidentBatchSize]
	}

	now := s.clock.Now().UTC()
	normalized := make([]domain.ConnectorIncident, 0, len(inputs))
	for _, in := range inputs {
		normalized = append(normalized, normalizeIncident(actor, in, now))
	}

	saved, err := s.repo.InsertIncidents(ctx, normalized)
	if err != nil {
		return nil, err
	}

	for _, inc := range saved {
		s.emitIncidentTelemetry(inc)
	}
	return saved, nil
}

// RecordOnceForSession records an incident only if no incident of the same kind
// already exists for in.SessionCode. It returns (saved, true, nil) when a new
// incident was inserted, or (nil, false, nil) when one already exists.
func (s *IncidentService) RecordOnceForSession(ctx context.Context, actor domain.Actor, in domain.ConnectorIncident) (*domain.ConnectorIncident, bool, error) {
	now := s.clock.Now().UTC()
	inc := normalizeIncident(actor, in, now)
	if inc.SessionCode == "" {
		return nil, false, nil
	}

	if scoped, ok := s.repo.(ports.SessionScopedIncidentRepository); ok {
		saved, inserted, err := scoped.InsertIncidentIfAbsentForSession(ctx, inc)
		if err != nil || !inserted || saved == nil {
			return saved, inserted, err
		}
		s.emitIncidentTelemetry(*saved)
		return saved, true, nil
	}

	existing, err := s.repo.ListIncidents(ctx, domain.IncidentFilter{
		Kind:        inc.Kind,
		SessionCode: inc.SessionCode,
		Limit:       1,
	})
	if err != nil {
		return nil, false, err
	}
	if len(existing) > 0 {
		return nil, false, nil
	}

	saved, err := s.repo.InsertIncidents(ctx, []domain.ConnectorIncident{inc})
	if err != nil {
		return nil, false, err
	}
	if len(saved) == 0 {
		return nil, false, nil
	}
	s.emitIncidentTelemetry(saved[0])
	return &saved[0], true, nil
}

func normalizeIncident(actor domain.Actor, in domain.ConnectorIncident, now time.Time) domain.ConnectorIncident {
	ownerID := in.OwnerUserID
	if ownerID == nil && actor.UserID > 0 {
		uid := actor.UserID
		ownerID = &uid
	}
	kind := domain.NormalizeIncidentKind(in.Kind)
	severity := domain.NormalizeIncidentSeverity(in.Severity)
	machine := strings.TrimSpace(in.Machine)
	if machine == "" {
		machine = strings.TrimSpace(actor.MachineName)
	}
	msg := domain.TruncateIncidentMessage(in.Message)
	if msg == "" {
		msg = kind
	}
	occurredAt := in.OccurredAt.UTC()
	if occurredAt.IsZero() {
		occurredAt = now
	}
	return domain.ConnectorIncident{
		Kind:        kind,
		Severity:    severity,
		Machine:     machine,
		OwnerUserID: ownerID,
		Agent:       strings.TrimSpace(in.Agent),
		SessionCode: strings.TrimSpace(in.SessionCode),
		Tool:        strings.TrimSpace(in.Tool),
		Message:     msg,
		Details:     domain.TruncateIncidentDetails(in.Details),
		OccurredAt:  occurredAt,
		CreatedAt:   now,
	}
}

func (s *IncidentService) emitIncidentTelemetry(inc domain.ConnectorIncident) {
	if s.metrics != nil {
		s.metrics.IncConnectorIncident(inc.Kind, inc.Severity)
	}
	attrs := []any{
		slog.Int64("incident_id", inc.ID),
		slog.String("kind", inc.Kind),
		slog.String("severity", inc.Severity),
		slog.String("machine", inc.Machine),
		slog.String("agent", inc.Agent),
		slog.String("session_code", inc.SessionCode),
		slog.String("tool", inc.Tool),
		slog.Int("message_length", utf8.RuneCountInString(inc.Message)),
	}
	if inc.Severity == domain.IncidentSeverityError || inc.Severity == domain.IncidentSeverityCritical {
		s.logger.Error("connector incident recorded", attrs...)
	} else {
		s.logger.Warn("connector incident recorded", attrs...)
	}
}

// List returns recent connector incidents matching filter ordered by created_at DESC.
func (s *IncidentService) List(ctx context.Context, filter domain.IncidentFilter) ([]domain.ConnectorIncident, error) {
	filter.Limit = domain.NormalizeIncidentLimit(filter.Limit)
	filter.Kind = strings.TrimSpace(filter.Kind)
	filter.Severity = strings.TrimSpace(filter.Severity)
	filter.SessionCode = strings.TrimSpace(filter.SessionCode)
	return s.repo.ListIncidents(ctx, filter)
}
