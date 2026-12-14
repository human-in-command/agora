package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.SessionUsageRepository = (*SessionRepo)(nil)

// ListOwnerRepoColors returns the repository color slot assignments for ownerUserID.
func (r *SessionRepo) ListOwnerRepoColors(ctx context.Context, ownerUserID int64) (map[string]int, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT repo, slot FROM repo_colors WHERE owner_user_id = $1
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owner repo colors: %w", err)
	}
	defer rows.Close()

	out := make(map[string]int)
	for rows.Next() {
		var rName string
		var slot int
		if err := rows.Scan(&rName, &slot); err != nil {
			return nil, fmt.Errorf("scan owner repo color: %w", err)
		}
		out[rName] = slot
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owner repo colors: %w", err)
	}
	return out, nil
}

// ListUsageSessions returns non-human sessions owned by ownerUserID that are
// either still open or have activity minutes at or after since.
func (r *SessionRepo) ListUsageSessions(ctx context.Context, ownerUserID int64, since time.Time) ([]ports.UsageSessionRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, COALESCE(s.role, ''), a.name, a.agent_type, m.name,
		       COALESCE(NULLIF(a.repo, ''), '?'),
		       COALESCE(NULLIF(s.adapter, ''), a.agent_type),
		       s.model, s.reasoning, s.started_at, s.ended_at,
		       sm.context_used, sm.context_max,
		       COALESCE(SUM(am.input_tokens), 0),
		       COALESCE(SUM(am.output_tokens), 0),
		       COALESCE(SUM(am.cache_read_tokens), 0),
		       COALESCE(SUM(am.cache_write_tokens), 0),
		       COALESCE(SUM(am.requests), 0)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		LEFT JOIN activity_minutes am ON am.session_id = s.id AND am.minute >= $2
		WHERE m.owner_user_id = $1
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND (s.ended_at IS NULL OR am.session_id IS NOT NULL)
		GROUP BY s.id, a.id, m.id, sm.context_used, sm.context_max
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list usage sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.UsageSessionRow
	for rows.Next() {
		var row ports.UsageSessionRow
		if err := rows.Scan(
			&row.ID, &row.Role, &row.Agent, &row.AgentType, &row.Machine, &row.Repo, &row.Adapter,
			&row.Model, &row.Reasoning, &row.StartedAt, &row.EndedAt,
			&row.ContextUsed, &row.ContextMax,
			&row.InTok, &row.OutTok, &row.CRTok, &row.CWTok, &row.Requests,
		); err != nil {
			return nil, fmt.Errorf("scan usage session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage sessions: %w", err)
	}
	return out, nil
}

// ListSessionSpawnActions returns spawn actions whose result.session_id matches
// any ID in sessionIDs.
func (r *SessionRepo) ListSessionSpawnActions(ctx context.Context, sessionIDs []int64) ([]ports.SessionSpawnActionRow, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT result, requester_handle, origin_thread_id, parameters
		FROM actions
		WHERE type IN ('agora/host.session.spawn', 'spawn')
		  AND result IS NOT NULL
		  AND (result->>'session_id') ~ '^[0-9]+$'
		  AND (result->>'session_id')::bigint = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("list session spawn actions: %w", err)
	}
	defer rows.Close()

	var out []ports.SessionSpawnActionRow
	for rows.Next() {
		var row ports.SessionSpawnActionRow
		if err := rows.Scan(&row.ResultRaw, &row.RequesterHandle, &row.OriginThreadID, &row.ParametersRaw); err != nil {
			return nil, fmt.Errorf("scan session spawn action: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session spawn actions: %w", err)
	}
	return out, nil
}

// ListThreadSubjectsByIDs returns a map from thread ID to subject for threadIDs.
func (r *SessionRepo) ListThreadSubjectsByIDs(ctx context.Context, threadIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(threadIDs))
	if len(threadIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, subject FROM threads WHERE id = ANY($1::bigint[])
	`, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("list thread subjects: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var tid int64
		var subj string
		if err := rows.Scan(&tid, &subj); err != nil {
			return nil, fmt.Errorf("scan thread subject: %w", err)
		}
		out[tid] = subj
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread subjects: %w", err)
	}
	return out, nil
}

// GetOldestActivityMinute returns the oldest minute retained in activity_minutes.
func (r *SessionRepo) GetOldestActivityMinute(ctx context.Context) (*time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var oldest *time.Time
	if err := q.QueryRow(ctx, `SELECT min(minute) FROM activity_minutes`).Scan(&oldest); err != nil {
		return nil, fmt.Errorf("get oldest activity minute: %w", err)
	}
	return oldest, nil
}

// ListUsageMinuteSamples aggregates token and request counters per (session, bar, reasoning)
// bucket starting at since.
func (r *SessionRepo) ListUsageMinuteSamples(
	ctx context.Context,
	sessionIDs []int64,
	since time.Time,
	stepSeconds float64,
	maxBar int64,
) (map[int64][]domain.UsageMinuteSample, error) {
	out := make(map[int64][]domain.UsageMinuteSample)
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT session_id, LEAST(FLOOR(EXTRACT(EPOCH FROM minute - $2) / $3)::bigint, $4) AS bar,
		       COALESCE(reasoning, ''),
		       SUM(input_tokens)::bigint, SUM(output_tokens)::bigint,
		       SUM(cache_read_tokens)::bigint, SUM(cache_write_tokens)::bigint,
		       SUM(requests)::bigint
		FROM activity_minutes
		WHERE minute >= $2 AND session_id = ANY($1::bigint[])
		GROUP BY session_id, bar, COALESCE(reasoning, '')
		HAVING SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) > 0
		    OR SUM(requests) > 0
		ORDER BY session_id, bar, COALESCE(reasoning, '')
	`, sessionIDs, since, stepSeconds, maxBar)
	if err != nil {
		return nil, fmt.Errorf("list usage minute samples: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var s domain.UsageMinuteSample
		if err := rows.Scan(&id, &s.Bar, &s.Reasoning, &s.Input, &s.Output, &s.CacheRead, &s.CacheWrite, &s.Requests); err != nil {
			return nil, fmt.Errorf("scan usage minute sample: %w", err)
		}
		out[id] = append(out[id], s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage minute samples: %w", err)
	}
	return out, nil
}
