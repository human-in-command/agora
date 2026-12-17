package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/ports"
	"agora/server/internal/sqllisting"
)

var _ ports.SessionUIListRepository = (*SessionRepo)(nil)

// ListUISessions returns active and recently ended (or hibernated) sessions
// owned by ownerUserID ordered by open status then session ID.
func (r *SessionRepo) ListUISessions(ctx context.Context, ownerUserID int64) ([]ports.UISessionListRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, uiSessionsListQuery(), ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list ui sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.UISessionListRow
	for rows.Next() {
		var sr ports.UISessionListRow
		if err := rows.Scan(
			&sr.ID, &sr.AgentID, &sr.MachineID, &sr.Code, &sr.Role, &sr.Agent, &sr.Handle, &sr.Machine, &sr.AgentType, &sr.Repo,
			&sr.CWD,
			&sr.StartedAt, &sr.EndedAt, &sr.EndReason, &sr.LastSeenAt,
			&sr.Model, &sr.Reasoning, &sr.ToolAccountID, &sr.AccountProvider, &sr.AccountLabel, &sr.BillingTier, &sr.DelivBlocked,
			&sr.AutoExcl, &sr.Deliverer, &sr.HeartbeatAt, &sr.Caps, &sr.InstCaps,
			&sr.CtxUsed, &sr.CtxMax, &sr.MNature, &sr.MState, &sr.MReason, &sr.MMeasuredAt, &sr.MMeasuredFor,
			&sr.TokensInput, &sr.TokensOutput, &sr.TokensCacheRead, &sr.TokensCacheWrite, &sr.TokensRequests,
			&sr.HandoffID, &sr.HandoffState, &sr.HandoffHasNote, &sr.HandoffTrigger, &sr.HandoffReason,
		); err != nil {
			return nil, fmt.Errorf("scan ui session row: %w", err)
		}
		out = append(out, sr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ui sessions: %w", err)
	}
	return out, nil
}

// ListAgentThreadParticipations returns thread participations for the given agentIDs.
func (r *SessionRepo) ListAgentThreadParticipations(ctx context.Context, agentIDs []int64) ([]ports.AgentThreadParticipationRow, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tp.agent_id, t.id, t.subject, t.state, tp.session_id
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		WHERE tp.agent_id = ANY($1::bigint[])
		ORDER BY t.id ASC
	`, agentIDs)
	if err != nil {
		return nil, fmt.Errorf("list agent thread participations: %w", err)
	}
	defer rows.Close()

	var out []ports.AgentThreadParticipationRow
	for rows.Next() {
		var row ports.AgentThreadParticipationRow
		if err := rows.Scan(&row.AgentID, &row.ThreadID, &row.Subject, &row.State, &row.SessionID); err != nil {
			return nil, fmt.Errorf("scan agent thread participation: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agent thread participations: %w", err)
	}
	return out, nil
}

// ListUISessionLastMessages returns the latest non-deleted message timestamp per session.
func (r *SessionRepo) ListUISessionLastMessages(ctx context.Context, sessionIDs []int64) (map[int64]time.Time, error) {
	out := make(map[int64]time.Time, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT author_session, MAX(created_at)
		FROM messages
		WHERE author_session = ANY($1::bigint[]) AND deleted_at IS NULL
		GROUP BY author_session
	`, sessionIDs)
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

// ListOpenSessionActions returns unfinished actions targeting sessionIDs ordered newest first.
func (r *SessionRepo) ListOpenSessionActions(ctx context.Context, sessionIDs []int64) ([]ports.SessionOpenActionRow, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT target_session_id, id, type, state, parameters, requested_at
		FROM actions
		WHERE target_session_id = ANY($1::bigint[])
		  AND finished_at IS NULL
		ORDER BY id DESC
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("list open session actions: %w", err)
	}
	defer rows.Close()

	var out []ports.SessionOpenActionRow
	for rows.Next() {
		var row ports.SessionOpenActionRow
		if err := rows.Scan(&row.TargetSessionID, &row.ID, &row.Type, &row.State, &row.Parameters, &row.RequestedAt); err != nil {
			return nil, fmt.Errorf("scan open session action: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate open session actions: %w", err)
	}
	return out, nil
}

// ListSessionTakeoverSources returns handoff predecessor metadata for successor sessionIDs.
func (r *SessionRepo) ListSessionTakeoverSources(ctx context.Context, sessionIDs []int64) ([]ports.SessionTakeoverRow, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.successor_session_id, ps.id, ps.code, COALESCE(NULLIF(ps.role, ''), ps.code)
		FROM handoffs h
		JOIN sessions ps ON ps.id = h.session_id
		WHERE h.successor_session_id = ANY($1::bigint[])
		ORDER BY h.id DESC
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("list session takeover sources: %w", err)
	}
	defer rows.Close()

	var out []ports.SessionTakeoverRow
	for rows.Next() {
		var row ports.SessionTakeoverRow
		if err := rows.Scan(&row.SuccessorSessionID, &row.PrevID, &row.PrevCode, &row.PrevName); err != nil {
			return nil, fmt.Errorf("scan session takeover source: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session takeover sources: %w", err)
	}
	return out, nil
}

// ListSpawnedSessionIDs returns the subset of sessionIDs created by an Odea spawn/launch action.
func (r *SessionRepo) ListSpawnedSessionIDs(ctx context.Context, sessionIDs []int64) (map[int64]bool, error) {
	out := make(map[int64]bool)
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT (result->>'session_id')::bigint
		FROM actions
		WHERE type IN ('agora/host.session.spawn', 'launch', 'spawn')
		  AND result IS NOT NULL
		  AND (result->>'session_id') ~ '^[0-9]+$'
		  AND (result->>'session_id')::bigint = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("list spawned session ids: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var sid int64
		if err := rows.Scan(&sid); err != nil {
			return nil, fmt.Errorf("scan spawned session id: %w", err)
		}
		out[sid] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate spawned session ids: %w", err)
	}
	return out, nil
}

// uiSessionsListQuery is the query text of ListUISessions. It is a function so a
// test can read the text without a database: the listing rule has to be
// concatenated into the statement, never quoted inside it.
func uiSessionsListQuery() string {
	return `
		SELECT s.id, s.agent_id, m.id, s.code, COALESCE(s.role, ''), a.name,
		       a.name || '@' || m.name, m.name, a.agent_type,
		       COALESCE(NULLIF(a.repo, ''), 'aucun'),
		       COALESCE(s.cwd, ''),
		       s.started_at, s.ended_at, s.end_reason, s.last_seen_at,
		       s.model, s.reasoning, s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, ''),
		       CASE WHEN LOWER(COALESCE(ta.type, '')) = 'local' THEN 'local'
		            ELSE COALESCE(NULLIF(ta.billing_tier_override, ''), NULLIF(ta.billing_tier, ''), '') END,
		       s.delivery_blocked,
		       s.auto_successor_excluded, COALESCE(sd.deliverer, s.deliverer), COALESCE(sd.heartbeat_at, s.deliverer_at),
		       s.capabilities,
		       (SELECT i.capabilities FROM installations i
		        WHERE i.machine_id = m.id AND LOWER(i.tool) = LOWER(a.agent_type) LIMIT 1),
		       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
		       sm.tokens_input, sm.tokens_output, sm.tokens_cache_read, sm.tokens_cache_write, sm.tokens_request_count,
		       h.id, h.state, h.has_note, h.trigger_kind, h.reason
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		LEFT JOIN LATERAL (
			SELECT id, state, (handoff_note IS NOT NULL AND handoff_note <> '') AS has_note, trigger_kind, reason
			FROM handoffs
			WHERE session_id = s.id AND state IN ('handoff_note', 'launch', 'hibernated')
			ORDER BY id DESC
			LIMIT 1
		) h ON TRUE
		WHERE m.owner_user_id = $1
		  AND ` + sqllisting.SessionListed("h.state", "(s.ended_at IS NULL OR s.ended_at >= now() - interval '7 days')") + `
		ORDER BY (s.ended_at IS NOT NULL) ASC, s.id ASC
	`
}
