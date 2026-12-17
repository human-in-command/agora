package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.LevelsPanelRepository = (*OrchestrationRepo)(nil)

// maxQuotaHistoryRows bounds one read of quota_history, newest measures first.
const maxQuotaHistoryRows = 20000

// ListQuotaHistorySince returns the quota measures taken since a moment, oldest first.
func (r *OrchestrationRepo) ListQuotaHistorySince(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.QuotaWindow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tool_account_id, scope, window_name, utilization, resets_at, measured_at
		FROM (
			SELECT id, tool_account_id, scope, window_name, utilization, resets_at, measured_at
			FROM quota_history
			WHERE owner_user_id = $1 AND measured_at >= $2
			ORDER BY measured_at DESC, id DESC
			LIMIT $3
		) recent
		ORDER BY measured_at ASC, id ASC
	`, ownerUserID, since, maxQuotaHistoryRows)
	if err != nil {
		return nil, fmt.Errorf("list quota history for owner %d: %w", ownerUserID, err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.QuotaWindow, error) {
		var w domain.QuotaWindow
		err := row.Scan(&w.ToolAccountID, &w.Scope, &w.WindowName, &w.Utilization, &w.ResetsAt, &w.MeasuredAt)
		return w, err
	})
}

// ListProviderLastLaunches returns, per provider, the date of the last real
// launch on the owner's machines and tool accounts: done spawn actions,
// handoffs excluded, one query over the launches already recorded (#970).
func (r *OrchestrationRepo) ListProviderLastLaunches(ctx context.Context, ownerUserID int64) ([]domain.ProviderLastLaunch, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT COALESCE(NULLIF(lower(ta.provider), ''), ''),
		       MAX(COALESCE(a.finished_at, a.requested_at))
		FROM actions a
		JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines m ON m.id = i.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = COALESCE(a.target_tool_account_id, i.tool_account_id)
		WHERE a.type = $2
		  AND a.state = 'done'
		  AND COALESCE(a.parameters->>'handoff_id', '0') = '0'
		  AND (
		      (m.owner_user_id = $1 AND m.retired_at IS NULL)
		      OR ta.owner_user_id = $1
		  )
		GROUP BY 1
	`, ownerUserID, domain.ActionTypeSessionSpawn)
	if err != nil {
		return nil, fmt.Errorf("list provider last launches for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()
	var out []domain.ProviderLastLaunch
	for rows.Next() {
		var l domain.ProviderLastLaunch
		if err := rows.Scan(&l.Provider, &l.At); err != nil {
			return nil, fmt.Errorf("scan provider last launch for owner %d: %w", ownerUserID, err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListRecentLaunches returns the latest sessions really started on the owner's
// machines, newest first, handoffs excluded. What the launch did not set (the
// model or effort of a tool's default) is read on the session.
//
// The parameters hold the whole brief of a launch, so they are read on the
// latest ones only, and once each.
func (r *OrchestrationRepo) ListRecentLaunches(ctx context.Context, ownerUserID int64, limit int) ([]domain.LevelsPanelLaunch, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH latest AS MATERIALIZED (
			SELECT a.id, COALESCE(a.finished_at, a.requested_at) AS at,
			       a.origin_thread_id, a.parameters, a.result
			FROM actions a
			JOIN installations i ON i.id = a.target_installation_id
			JOIN machines m ON m.id = i.machine_id
			WHERE m.owner_user_id = $1
			  AND a.type = $2
			  AND a.state = 'done'
			ORDER BY a.id DESC
			LIMIT 4 * $3::int
		)
		SELECT l.id, l.at,
		       COALESCE(NULLIF(s.role, ''), NULLIF(p.role, ''), s.code),
		       COALESCE(p.level, ''),
		       COALESCE(NULLIF(p.model, ''), s.model, ''),
		       COALESCE(NULLIF(p.reasoning, ''), s.reasoning, ''),
		COALESCE(jsonb_typeof(p.level_fallback) = 'object', FALSE),
		       l.origin_thread_id, s.id
		FROM latest l
		CROSS JOIN LATERAL jsonb_to_record(l.parameters) AS p(
			role text, level text, model text, reasoning text,
			level_fallback jsonb, handoff_id text)
		JOIN sessions s ON s.id = CASE
			WHEN (l.result->>'session_id') ~ '^[0-9]{1,18}$' THEN (l.result->>'session_id')::bigint
		END
		WHERE COALESCE(p.handoff_id, '0') = '0'
		ORDER BY l.id DESC
		LIMIT $3
	`, ownerUserID, domain.ActionTypeSessionSpawn, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent launches for owner %d: %w", ownerUserID, err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.LevelsPanelLaunch, error) {
		var l domain.LevelsPanelLaunch
		err := row.Scan(&l.ActionID, &l.At, &l.Name, &l.Level, &l.Model, &l.Effort,
			&l.Fallback, &l.ThreadID, &l.SessionID)
		l.RequestedLevel = l.Level
		return l, err
	})
}

// ListRecentHandoffs returns the latest completed handoffs between the owner's
// sessions, newest first.
func (r *OrchestrationRepo) ListRecentHandoffs(ctx context.Context, ownerUserID int64, limit int) ([]domain.LevelsPanelHandoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, COALESCE(h.done_at, h.requested_at),
		       COALESCE(NULLIF(succ.role, ''), NULLIF(pred.role, ''), succ.code),
		       h.trigger_kind,
		       COALESCE(pred.model, ''), COALESCE(pred.reasoning, ''),
		       COALESCE(NULLIF(h.parameters->>'model', ''), succ.model, ''),
		       COALESCE(NULLIF(h.parameters->>'reasoning', ''), succ.reasoning, ''),
		       t.id, succ.id
		FROM handoffs h
		JOIN sessions pred ON pred.id = h.session_id
		JOIN sessions succ ON succ.id = h.successor_session_id
		JOIN agents ag ON ag.id = succ.agent_id
		JOIN machines m ON m.id = ag.machine_id
		LEFT JOIN LATERAL (
			SELECT th.id
			FROM thread_participants tp
			JOIN threads th ON th.id = tp.thread_id
			WHERE tp.session_id = succ.id AND th.state = 'open'
			ORDER BY th.last_activity_at DESC, th.id DESC
			LIMIT 1
		) t ON TRUE
		WHERE m.owner_user_id = $1 AND h.state = 'done'
		ORDER BY COALESCE(h.done_at, h.requested_at) DESC, h.id DESC
		LIMIT $2
	`, ownerUserID, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent handoffs for owner %d: %w", ownerUserID, err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.LevelsPanelHandoff, error) {
		var h domain.LevelsPanelHandoff
		err := row.Scan(&h.HandoffID, &h.At, &h.Name, &h.Trigger, &h.FromModel, &h.FromEffort,
			&h.ToModel, &h.ToEffort, &h.ThreadID, &h.SessionID)
		return h, err
	})
}

// ListOpenSessionModels returns the owner's open sessions with what each runs.
func (r *OrchestrationRepo) ListOpenSessionModels(ctx context.Context, ownerUserID int64) ([]domain.LevelsPanelSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.code, COALESCE(s.role, ''), a.agent_type,
		       COALESCE(s.model, ''), COALESCE(s.reasoning, ''),
		       act.parameters
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN actions act ON act.id = s.spawn_action_id
		WHERE m.owner_user_id = $1 AND s.ended_at IS NULL
		ORDER BY s.id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list open session models for owner %d: %w", ownerUserID, err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.LevelsPanelSession, error) {
		var s domain.LevelsPanelSession
		var params []byte
		err := row.Scan(&s.ID, &s.Code, &s.Name, &s.Tool, &s.Model, &s.Effort, &params)
		s.RequestedLevel = domain.ParseActionLaunchLevel(params)
		return s, err
	})
}
