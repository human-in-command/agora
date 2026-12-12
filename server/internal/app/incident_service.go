package app

import (
	"context"
	"log/slog"
	"strings"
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
	var ownerID *int64
	if actor.UserID > 0 {
		uid := actor.UserID
		ownerID = &uid
	}
	normalized := make([]domain.ConnectorIncident, 0, len(inputs))
	for _, in := range inputs {
		kind := domain.NormalizeIncidentKind(in.Kind)
		severity := domain.NormalizeIncidentSeverity(in.Severity)
		machine := strings.TrimSpace(in.Machine)
		if machine == "" {
			machine = strings.TrimSpace(actor.MachineName)
		}
		agent := strings.TrimSpace(in.Agent)
		sessionCode := strings.TrimSpace(in.SessionCode)
		tool := strings.TrimSpace(in.Tool)
		msg := domain.TruncateIncidentMessage(in.Message)
		if msg == "" {
			msg = kind
		}
		details := domain.TruncateIncidentDetails(in.Details)
		occurredAt := in.OccurredAt.UTC()
		if occurredAt.IsZero() {
			occurredAt = now
		}

		normalized = append(normalized, domain.ConnectorIncident{
			Kind:        kind,
			Severity:    severity,
			Machine:     machine,
			OwnerUserID: ownerID,
			Agent:       agent,
			SessionCode: sessionCode,
			Tool:        tool,
			Message:     msg,
			Details:     details,
			OccurredAt:  occurredAt,
			CreatedAt:   now,
		})
	}

	saved, err := s.repo.InsertIncidents(ctx, normalized)
	if err != nil {
		return nil, err
	}

	for _, inc := range saved {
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
	return saved, nil
}

// List returns recent connector incidents matching filter ordered by created_at DESC.
func (s *IncidentService) List(ctx context.Context, filter domain.IncidentFilter) ([]domain.ConnectorIncident, error) {
	filter.Limit = domain.NormalizeIncidentLimit(filter.Limit)
	filter.Kind = strings.TrimSpace(filter.Kind)
	filter.Severity = strings.TrimSpace(filter.Severity)
	filter.SessionCode = strings.TrimSpace(filter.SessionCode)
	return s.repo.ListIncidents(ctx, filter)
}
