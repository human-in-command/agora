package postgres

import (
	"context"
	"fmt"

	"agora/server/internal/ports"
	"agora/server/internal/sqllisting"
)

var _ ports.SessionPulseRepository = (*SessionRepo)(nil)

// ListPulseAgents returns non-retired agents visible to the actor ordered by handle.
func (r *SessionRepo) ListPulseAgents(ctx context.Context, platformAdmin bool, userID int64) ([]ports.PulseAgentRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, m.id, COALESCE(m.owner_user_id, 0), a.name, m.name, m.kind, a.agent_type,
		       COALESCE(NULLIF(a.repo, ''), 'aucun'), a.created_at, a.last_seen_at,
		       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END AS handle
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.retired_at IS NULL
		  AND (
		    $1::boolean
		    OR m.owner_user_id = $2
		    OR EXISTS (
		      SELECT 1
		      FROM sessions s
		      JOIN thread_participants tp ON tp.session_id = s.id
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE s.agent_id = a.id
		        AND (s.ended_at IS NULL OR EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state IN ('hibernated', 'launch')))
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
		ORDER BY handle ASC
	`, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list pulse agents: %w", err)
	}
	defer rows.Close()

	var out []ports.PulseAgentRow
	for rows.Next() {
		var row ports.PulseAgentRow
		if err := rows.Scan(
			&row.ID, &row.MachineID, &row.OwnerUserID, &row.Name, &row.Machine,
			&row.MachineKind, &row.AgentType, &row.Repo, &row.CreatedAt, &row.LastSeenAt, &row.Handle,
		); err != nil {
			return nil, fmt.Errorf("scan pulse agent: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pulse agents: %w", err)
	}
	return out, nil
}

// ListPulseAgentThreadPairs returns distinct (agent_id, thread_id) pairs visible
// to the actor for the given agentIDs.
func (r *SessionRepo) ListPulseAgentThreadPairs(ctx context.Context, agentIDs []int64, platformAdmin bool, userID int64) ([]ports.PulseAgentThreadPair, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT tp.agent_id, tp.thread_id
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		WHERE tp.agent_id = ANY($1::bigint[])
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
	`, agentIDs, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list pulse agent thread pairs: %w", err)
	}
	defer rows.Close()

	var out []ports.PulseAgentThreadPair
	for rows.Next() {
		var pair ports.PulseAgentThreadPair
		if err := rows.Scan(&pair.AgentID, &pair.ThreadID); err != nil {
			return nil, fmt.Errorf("scan pulse agent thread pair: %w", err)
		}
		out = append(out, pair)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pulse agent thread pairs: %w", err)
	}
	return out, nil
}

// ListPulseEndedSessionPairs returns ended (agent_id, session_id) pairs owned
// by the actor (or all if platformAdmin) for the given agentIDs.
func (r *SessionRepo) ListPulseEndedSessionPairs(ctx context.Context, agentIDs []int64, platformAdmin bool, userID int64) ([]ports.PulseAgentSessionPair, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.agent_id, s.id
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.agent_id = ANY($1::bigint[])
		  AND s.ended_at IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state IN ('hibernated', 'launch'))
		  AND ($2::boolean OR m.owner_user_id = $3)
	`, agentIDs, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list pulse ended session pairs: %w", err)
	}
	defer rows.Close()

	var out []ports.PulseAgentSessionPair
	for rows.Next() {
		var pair ports.PulseAgentSessionPair
		if err := rows.Scan(&pair.AgentID, &pair.SessionID); err != nil {
			return nil, fmt.Errorf("scan pulse ended session pair: %w", err)
		}
		out = append(out, pair)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pulse ended session pairs: %w", err)
	}
	return out, nil
}

// ListPulseOpenSessions returns open sessions with deliverer and metric fields
// visible to the actor for the given agentIDs.
func (r *SessionRepo) ListPulseOpenSessions(ctx context.Context, agentIDs []int64, platformAdmin bool, userID int64) ([]ports.PulseOpenSessionRow, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, pulseOpenSessionsQuery(), agentIDs, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list pulse open sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.PulseOpenSessionRow
	for rows.Next() {
		var row ports.PulseOpenSessionRow
		if err := rows.Scan(
			&row.AgentID, &row.SessionID, &row.Code, &row.Role, &row.Adapter, &row.SessionKey,
			&row.StartedAt, &row.LastSeenAt,
			&row.WakeMode, &row.Deliverer, &row.HeartbeatAt,
			&row.PID, &row.CWD, &row.DeliveryBlocked, &row.DeliveryBlockedAt, &row.Model,
			&row.ToolAccountID, &row.AccountProvider, &row.AccountLabel,
			&row.ContextUsed, &row.ContextMax, &row.MetricNature, &row.MetricState,
			&row.MetricReason, &row.MetricMeasuredAt, &row.MetricMeasuredFor,
			&row.Hibernated, &row.HandoffState,
		); err != nil {
			return nil, fmt.Errorf("scan pulse open session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pulse open sessions: %w", err)
	}
	return out, nil
}

// pulseOpenSessionsQuery is the query text of ListPulseOpenSessions. It is a
// function so a test can read the text without a database: the listing rule has
// to be concatenated into the statement, never quoted inside it.
func pulseOpenSessionsQuery() string {
	return `
		SELECT s.agent_id, s.id, s.code, COALESCE(s.role, ''), COALESCE(s.adapter, ''), COALESCE(s.session_key, ''),
		       s.started_at, s.last_seen_at,
		       s.wake_mode, COALESCE(sd.deliverer, s.deliverer), COALESCE(sd.heartbeat_at, s.deliverer_at),
		       s.pid, s.cwd, s.delivery_blocked, s.delivery_blocked_at, s.model,
		       s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, ''),
		       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
		       hh.state IS NOT NULL AS hibernated, COALESCE(hh.state, '') AS handoff_state
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		LEFT JOIN LATERAL (
			SELECT h.state
			FROM handoffs h
			WHERE h.session_id = s.id
			  AND h.state IN ('hibernated', 'launch')
			ORDER BY h.id DESC
			LIMIT 1
		) hh ON TRUE
		WHERE s.agent_id = ANY($1::bigint[])
		  AND ` + sqllisting.SessionListed("hh.state", "(s.ended_at IS NULL OR hh.state IS NOT NULL)") + `
		  AND (
		    $2::boolean
		    OR m.owner_user_id = $3
		    OR EXISTS (
		      SELECT 1
		      FROM thread_participants tp
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE tp.session_id = s.id
		        AND t.state = 'open'
		        AND (
		          t.owner_user_id = $3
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
		    )
		  )
		ORDER BY s.agent_id ASC, s.id ASC
	`
}
