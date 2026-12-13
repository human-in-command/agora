package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// IncidentRepo implements ports.IncidentRepository backed by PostgreSQL.
type IncidentRepo struct {
	pool *pgxpool.Pool
}

var (
	_ ports.IncidentRepository              = (*IncidentRepo)(nil)
	_ ports.SessionScopedIncidentRepository = (*IncidentRepo)(nil)
)

// NewIncidentRepo constructs an IncidentRepo bound to pool.
func NewIncidentRepo(pool *pgxpool.Pool) *IncidentRepo {
	return &IncidentRepo{pool: pool}
}

// InsertIncidents persists one or more connector incidents and returns them with database IDs.
func (r *IncidentRepo) InsertIncidents(ctx context.Context, incidents []domain.ConnectorIncident) ([]domain.ConnectorIncident, error) {
	if len(incidents) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	out := make([]domain.ConnectorIncident, 0, len(incidents))
	for _, inc := range incidents {
		details := inc.Details
		if len(details) == 0 {
			details = json.RawMessage(`{}`)
		}
		var saved domain.ConnectorIncident
		var rawDetails []byte
		err := q.QueryRow(ctx, `
			INSERT INTO connector_incidents (
				kind, severity, machine, owner_user_id, agent, session_code, tool,
				message, details, occurred_at, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11)
			RETURNING id, kind, severity, machine, owner_user_id, agent, session_code, tool,
			          message, details, occurred_at, created_at
		`,
			inc.Kind,
			inc.Severity,
			inc.Machine,
			inc.OwnerUserID,
			inc.Agent,
			inc.SessionCode,
			inc.Tool,
			inc.Message,
			string(details),
			inc.OccurredAt,
			inc.CreatedAt,
		).Scan(
			&saved.ID,
			&saved.Kind,
			&saved.Severity,
			&saved.Machine,
			&saved.OwnerUserID,
			&saved.Agent,
			&saved.SessionCode,
			&saved.Tool,
			&saved.Message,
			&rawDetails,
			&saved.OccurredAt,
			&saved.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("insert connector incident: %w", err)
		}
		saved.Details = json.RawMessage(rawDetails)
		out = append(out, saved)
	}
	return out, nil
}

// ListIncidents returns recent connector incidents matching filter, ordered newest first.
func (r *IncidentRepo) ListIncidents(ctx context.Context, filter domain.IncidentFilter) ([]domain.ConnectorIncident, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		clauses []string
		args    []any
		argIdx  = 1
	)
	if filter.Since != nil {
		clauses = append(clauses, fmt.Sprintf("created_at >= $%d", argIdx))
		args = append(args, filter.Since.UTC())
		argIdx++
	}
	if kind := strings.TrimSpace(filter.Kind); kind != "" {
		clauses = append(clauses, fmt.Sprintf("kind = $%d", argIdx))
		args = append(args, kind)
		argIdx++
	}
	if sev := strings.TrimSpace(filter.Severity); sev != "" {
		clauses = append(clauses, fmt.Sprintf("severity = $%d", argIdx))
		args = append(args, sev)
		argIdx++
	}
	if code := strings.TrimSpace(filter.SessionCode); code != "" {
		clauses = append(clauses, fmt.Sprintf("session_code = $%d", argIdx))
		args = append(args, code)
		argIdx++
	}
	if filter.OwnerUserID != nil {
		clauses = append(clauses, fmt.Sprintf("owner_user_id = $%d", argIdx))
		args = append(args, *filter.OwnerUserID)
		argIdx++
	}

	limit := domain.NormalizeIncidentLimit(filter.Limit)
	query := `
		SELECT id, kind, severity, machine, owner_user_id, agent, session_code, tool,
		       message, details, occurred_at, created_at
		FROM connector_incidents
	`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", argIdx)
	args = append(args, limit)

	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list connector incidents: %w", err)
	}
	defer rows.Close()

	out := make([]domain.ConnectorIncident, 0)
	for rows.Next() {
		var inc domain.ConnectorIncident
		var rawDetails []byte
		if err := rows.Scan(
			&inc.ID,
			&inc.Kind,
			&inc.Severity,
			&inc.Machine,
			&inc.OwnerUserID,
			&inc.Agent,
			&inc.SessionCode,
			&inc.Tool,
			&inc.Message,
			&rawDetails,
			&inc.OccurredAt,
			&inc.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan connector incident: %w", err)
		}
		if len(rawDetails) == 0 {
			inc.Details = json.RawMessage(`{}`)
		} else {
			inc.Details = json.RawMessage(rawDetails)
		}
		out = append(out, inc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate connector incidents: %w", err)
	}
	return out, nil
}

// CountRecentSessionIncidents aggregates recent failure incidents per session_code
// for the given incident kinds since the cutoff timestamp.
func (r *IncidentRepo) CountRecentSessionIncidents(ctx context.Context, since time.Time, kinds []string) ([]domain.SessionIncidentCount, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT session_code,
		       COALESCE(MAX(agent), '') AS agent,
		       COALESCE(MAX(machine), '') AS machine,
		       COALESCE(MAX(tool), '') AS tool,
		       COUNT(*)::int AS cnt,
		       MAX(occurred_at) AS last_occurred_at
		FROM connector_incidents
		WHERE created_at >= $1
		  AND session_code <> ''
		  AND kind = ANY($2::text[])
		GROUP BY session_code
	`, since.UTC(), kinds)
	if err != nil {
		return nil, fmt.Errorf("count recent session incidents: %w", err)
	}
	defer rows.Close()

	var out []domain.SessionIncidentCount
	for rows.Next() {
		var row domain.SessionIncidentCount
		if err := rows.Scan(
			&row.SessionCode,
			&row.Agent,
			&row.Machine,
			&row.Tool,
			&row.Count,
			&row.LastOccurredAt,
		); err != nil {
			return nil, fmt.Errorf("scan session incident count: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session incident counts: %w", err)
	}
	return out, nil
}

// HasRecentStuckAlert reports whether a session_stuck alert with the same reason
// was already recorded for sessionCode at or after since.
func (r *IncidentRepo) HasRecentStuckAlert(ctx context.Context, sessionCode, reason string, since time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM connector_incidents
			WHERE session_code = $1
			  AND kind = $2
			  AND COALESCE(details->>'reason', '') = $3
			  AND created_at >= $4
		)
	`, sessionCode, domain.IncidentKindSessionStuck, reason, since.UTC()).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check recent stuck alert: %w", err)
	}
	return exists, nil
}

// InsertIncidentIfAbsentForSession atomically inserts inc only when no incident
// with the same (session_code, kind) already exists. It returns (saved, true, nil)
// when inserted, or (nil, false, nil) when one already exists.
func (r *IncidentRepo) InsertIncidentIfAbsentForSession(ctx context.Context, inc domain.ConnectorIncident) (*domain.ConnectorIncident, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	details := inc.Details
	if len(details) == 0 {
		details = json.RawMessage(`{}`)
	}
	var saved domain.ConnectorIncident
	var rawDetails []byte
	err := q.QueryRow(ctx, `
		INSERT INTO connector_incidents (
			kind, severity, machine, owner_user_id, agent, session_code, tool,
			message, details, occurred_at, created_at
		)
		SELECT $1::text, $2::text, $3::text, $4::bigint, $5::text, $6::text, $7::text,
		       $8::text, $9::jsonb, $10::timestamptz, $11::timestamptz
		WHERE NOT EXISTS (
			SELECT 1
			FROM connector_incidents
			WHERE session_code = $6::text
			  AND kind = $1::text
		)
		RETURNING id, kind, severity, machine, owner_user_id, agent, session_code, tool,
		          message, details, occurred_at, created_at
	`,
		inc.Kind,
		inc.Severity,
		inc.Machine,
		inc.OwnerUserID,
		inc.Agent,
		inc.SessionCode,
		inc.Tool,
		inc.Message,
		string(details),
		inc.OccurredAt,
		inc.CreatedAt,
	).Scan(
		&saved.ID,
		&saved.Kind,
		&saved.Severity,
		&saved.Machine,
		&saved.OwnerUserID,
		&saved.Agent,
		&saved.SessionCode,
		&saved.Tool,
		&saved.Message,
		&rawDetails,
		&saved.OccurredAt,
		&saved.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("insert connector incident if absent: %w", err)
	}
	saved.Details = json.RawMessage(rawDetails)
	return &saved, true, nil
}
