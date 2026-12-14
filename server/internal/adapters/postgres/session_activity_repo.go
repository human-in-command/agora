package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/ports"
)

var _ ports.SessionActivityRepository = (*SessionRepo)(nil)

// ListVisibleActivitySessions returns active non-human sessions visible to
// viewerUserID (or all active sessions when platformAdmin is true), optionally
// filtered by machine name.
func (r *SessionRepo) ListVisibleActivitySessions(
	ctx context.Context,
	platformAdmin bool,
	viewerUserID int64,
	machineFilter string,
) ([]ports.ActivitySessionRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT m.name, COALESCE(m.owner_user_id, 0), s.id, s.code, COALESCE(s.role, ''), a.name, a.agent_type,
		       COALESCE(NULLIF(a.repo, ''), 'aucun'),
		       s.capabilities,
		       sm.tokens_input, sm.tokens_output, sm.tokens_cache_read, sm.tokens_cache_write,
		       sm.tokens_request_count, sm.tokens_at
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.ended_at IS NULL
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND (
		    $1::boolean
		    OR m.owner_user_id = $2
		    OR EXISTS (
		      SELECT 1
		      FROM thread_participants tp
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE tp.session_id = s.id
		        AND t.state = 'open'
		        AND (
		          t.owner_user_id = $2
		          OR EXISTS (
		            SELECT 1
		            FROM team_members tm
		            JOIN teams team ON team.id = tm.team_id
		            LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		            WHERE tm.team_id = t.team_id
		              AND tm.user_id = $2
		              AND COALESCE(mb.role, 'member') <> 'guest'
		          )
		        )
		    )
		  )
		  AND ($3 = '' OR m.name = $3)
		ORDER BY m.name ASC, s.id ASC
	`, platformAdmin, viewerUserID, machineFilter)
	if err != nil {
		return nil, fmt.Errorf("list visible activity sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.ActivitySessionRow
	for rows.Next() {
		var row ports.ActivitySessionRow
		if err := rows.Scan(
			&row.MachineName, &row.OwnerUserID, &row.SessionID, &row.Code, &row.Role, &row.AgentName, &row.AgentType, &row.Repo,
			&row.CapabilitiesRaw,
			&row.TokensInput, &row.TokensOutput, &row.TokensCacheRead, &row.TokensCacheWrite, &row.TokensRequestCount, &row.TokensAt,
		); err != nil {
			return nil, fmt.Errorf("scan visible activity session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate visible activity sessions: %w", err)
	}
	return out, nil
}

// ListSessionLastMessages returns the latest visible non-deleted message
// timestamp authored by each session in sessionIDs.
func (r *SessionRepo) ListSessionLastMessages(
	ctx context.Context,
	sessionIDs []int64,
	platformAdmin bool,
	viewerUserID int64,
) (map[int64]time.Time, error) {
	out := make(map[int64]time.Time, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT m.author_session, MAX(m.created_at)
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		WHERE m.author_session = ANY($1::bigint[])
		  AND m.deleted_at IS NULL
		  AND (
		    $2::boolean
		    OR t.owner_user_id = $3
		    OR EXISTS (
		      SELECT 1
		      FROM team_members tm
		      JOIN teams team ON team.id = tm.team_id
		      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		      WHERE tm.team_id = t.team_id
		        AND tm.user_id = $3
		        AND COALESCE(mb.role, 'member') <> 'guest'
		    )
		  )
		GROUP BY m.author_session
	`, sessionIDs, platformAdmin, viewerUserID)
	if err != nil {
		return nil, fmt.Errorf("list session last messages: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var sid int64
		var ts time.Time
		if err := rows.Scan(&sid, &ts); err != nil {
			return nil, fmt.Errorf("scan session last message: %w", err)
		}
		out[sid] = ts
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session last messages: %w", err)
	}
	return out, nil
}

// SumSessionActivityMinutesSince aggregates working seconds, tokens, and
// requests per session since the given timestamp.
func (r *SessionRepo) SumSessionActivityMinutesSince(
	ctx context.Context,
	sessionIDs []int64,
	since time.Time,
) (map[int64]ports.ActivityHourSummary, error) {
	out := make(map[int64]ports.ActivityHourSummary, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT session_id,
		       COALESCE(SUM(working_seconds), 0),
		       COALESCE(SUM(input_tokens), 0),
		       COALESCE(SUM(output_tokens), 0),
		       COALESCE(SUM(cache_read_tokens), 0),
		       COALESCE(SUM(cache_write_tokens), 0),
		       COALESCE(SUM(requests), 0)
		FROM activity_minutes
		WHERE session_id = ANY($1::bigint[]) AND minute >= $2
		GROUP BY session_id
	`, sessionIDs, since)
	if err != nil {
		return nil, fmt.Errorf("sum session activity minutes: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var sid int64
		var hs ports.ActivityHourSummary
		if err := rows.Scan(
			&sid,
			&hs.WorkingSeconds,
			&hs.InputTokens,
			&hs.OutputTokens,
			&hs.CacheReadTokens,
			&hs.CacheWriteTokens,
			&hs.Requests,
		); err != nil {
			return nil, fmt.Errorf("scan session activity summary: %w", err)
		}
		out[sid] = hs
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session activity summaries: %w", err)
	}
	return out, nil
}

// ListActivityHistoryMinutes returns minute-level activity rows within
// [start, end) for non-human sessions matching viewerUserID and machineFilter.
func (r *SessionRepo) ListActivityHistoryMinutes(
	ctx context.Context,
	start, end time.Time,
	viewerUserID int64,
	machineFilter string,
) ([]ports.ActivityMinuteRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT am.session_id, am.minute,
		       am.working_seconds, am.input_tokens, am.output_tokens,
		       am.cache_read_tokens, am.cache_write_tokens, am.requests,
		       s.code, COALESCE(s.role, ''), s.ended_at IS NOT NULL,
		       a.name, a.agent_type, m.name
		FROM activity_minutes am
		JOIN sessions s ON s.id = am.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE am.minute >= $1
		  AND am.minute < $2
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND ($3::bigint = 0 OR m.owner_user_id = $3)
		  AND ($4::text = '' OR m.name = $4)
		ORDER BY m.name ASC, a.name ASC, am.session_id ASC, am.minute ASC
	`, start, end, viewerUserID, machineFilter)
	if err != nil {
		return nil, fmt.Errorf("query activity history: %w", err)
	}
	defer rows.Close()

	var out []ports.ActivityMinuteRow
	for rows.Next() {
		var row ports.ActivityMinuteRow
		if err := rows.Scan(
			&row.SessionID, &row.Minute,
			&row.WorkingSeconds, &row.InputTokens, &row.OutputTokens,
			&row.CacheReadTokens, &row.CacheWriteTokens, &row.Requests,
			&row.Code, &row.Role, &row.Ended,
			&row.AgentName, &row.AgentType, &row.MachineName,
		); err != nil {
			return nil, fmt.Errorf("scan activity history minute: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate activity history minutes: %w", err)
	}
	return out, nil
}
