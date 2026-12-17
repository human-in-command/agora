package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.WarmHibernateWorkerRepository  = (*WorkerRepo)(nil)
	_ ports.WarmHibernateHandoffRepository = (*OrchestrationRepo)(nil)
)

// ListWarmHibernateCandidates returns all open non-human sessions belonging to
// owners with warm_hibernate_enabled = TRUE along with their activity and
// metric snapshot for pure domain evaluation.
func (r *WorkerRepo) ListWarmHibernateCandidates(ctx context.Context) ([]ports.WarmHibernateCandidateRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id,
		       u.id,
		       u.login,
		       ag.machine_id,
		       (s.ended_at IS NOT NULL) AS session_ended,
		       s.auto_successor_excluded,
		       EXISTS (
		           SELECT 1
		           FROM actions la
		           LEFT JOIN installations li ON li.id = la.target_installation_id
		           WHERE la.type IN ('agora/host.session.spawn', 'spawn')
		             AND la.state IN ('done', 'in_progress')
		             AND (
		                 (s.spawn_action_id IS NOT NULL AND la.id = s.spawn_action_id)
		                 OR la.target_session_id = s.id
		                 OR (
		                     s.session_key IS NOT NULL
		                     AND length(btrim(s.session_key)) > 0
		                     AND (
		                         la.result->>'session_key' = s.session_key
		                         OR la.result->>'session_id' = s.session_key
		                     )
		                     AND (
		                         li.machine_id = ag.machine_id
		                         OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = ag.machine_id)
		                     )
		                 )
		             )
		       ) AS launched_by_agora,
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id AND h.state IN ('handoff_note', 'launch', 'hibernated')
		       ) AS has_active_handoff,
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'done'
		       ) AS already_relayed,
		       EXISTS (
		           SELECT 1 FROM actions act
		           WHERE act.target_session_id = s.id
		             AND act.type IN ('agora/session.terminate', 'terminate')
		             AND act.state IN ('requested', 'in_progress')
		       ) AS has_pending_terminate,
		       EXISTS (
		           SELECT 1
		           FROM thread_participants tp
		           JOIN threads t ON t.id = tp.thread_id
		           WHERE tp.session_id = s.id
		             AND t.state = 'open'
		             AND t.archived_at IS NULL
		       ) AS has_open_thread,
		       (
		           SELECT COUNT(*)::int FROM handoffs ha
		           WHERE ha.session_id = s.id
		             AND ha.state = 'abandoned'
		             AND ha.trigger_kind = 'hibernate'
		       ) AS abandoned_hibernate_count,
		       (
		           SELECT MAX(ha.abandoned_at) FROM handoffs ha
		           WHERE ha.session_id = s.id
		             AND ha.state = 'abandoned'
		             AND ha.trigger_kind = 'hibernate'
		       ) AS last_abandoned_hibernate_at,
		       s.started_at,
		       (
		           SELECT MAX(m.created_at)
		           FROM messages m
		           WHERE m.author_session = s.id
		       ) AS last_message_at,
		       (
		           SELECT MAX(am.minute)
		           FROM activity_minutes am
		           WHERE am.session_id = s.id
		             AND (
		                 am.working_seconds > 0
		                 OR am.requests > 0
		                 OR am.input_tokens > 0
		                 OR am.output_tokens > 0
		                 OR am.cache_write_tokens > 0
		             )
		       ) AS last_activity_minute,
		       COALESCE(sm.nature, '') AS metric_nature,
		       sm.context_used,
		       sm.tokens_request_count,
		       COALESCE((
		           SELECT SUM(am.input_tokens + am.output_tokens + am.cache_write_tokens)
		           FROM activity_minutes am
		           WHERE am.session_id = s.id
		             AND am.minute >= date_trunc('minute', s.started_at)
		       ), 0)::bigint AS activity_cumulative_tokens,
		       u.warm_hibernate_enabled,
		       u.warm_hibernate_idle_minutes,
		       u.warm_hibernate_context_min,
		       u.warm_hibernate_fallback_requests,
		       u.warm_hibernate_fallback_tokens
		FROM sessions s
		JOIN agents ag ON ag.id = s.agent_id
		JOIN machines m ON m.id = ag.machine_id
		JOIN users u ON u.id = m.owner_user_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.ended_at IS NULL
		  AND ag.agent_type <> 'human'
		  AND u.warm_hibernate_enabled = TRUE
		ORDER BY s.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list warm hibernate candidates: %w", err)
	}
	defer rows.Close()

	out := make([]ports.WarmHibernateCandidateRow, 0)
	for rows.Next() {
		var row ports.WarmHibernateCandidateRow
		if err := rows.Scan(
			&row.SessionID,
			&row.OwnerUserID,
			&row.OwnerLogin,
			&row.MachineID,
			&row.SessionEnded,
			&row.AutoSuccessorExcluded,
			&row.LaunchedByAgora,
			&row.HasActiveHandoff,
			&row.AlreadyRelayed,
			&row.HasPendingTerminate,
			&row.HasOpenThread,
			&row.AbandonedHibernateCount,
			&row.LastAbandonedHibernateAt,
			&row.StartedAt,
			&row.LastMessageAt,
			&row.LastActivityMinute,
			&row.MetricNature,
			&row.ContextUsed,
			&row.TokensRequestCount,
			&row.ActivityCumulativeToks,
			&row.Settings.Enabled,
			&row.Settings.IdleMinutes,
			&row.Settings.ContextMin,
			&row.Settings.FallbackRequests,
			&row.Settings.FallbackTokens,
		); err != nil {
			return nil, fmt.Errorf("scan warm hibernate candidate: %w", err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// UpdateHandoffNoteAndHibernate deposits the handoff note for a warm
// hibernation handoff and transitions it to state = 'hibernated' with due_at = NULL.
func (r *OrchestrationRepo) UpdateHandoffNoteAndHibernate(
	ctx context.Context,
	handoffID int64,
	noteText string,
	depositedAt time.Time,
) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'hibernated',
		    handoff_note = $2,
		    deposited_at = $3,
		    due_at = NULL
		WHERE id = $1 AND state = 'handoff_note'
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
	`, handoffID, noteText, depositedAt).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrConflict
		}
		return domain.Handoff{}, fmt.Errorf("update handoff %d note and hibernate: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

// ListHibernatedHandoffIDsForThread returns the IDs of all hibernated handoffs
// whose predecessor session participates in the given open, non-archived thread.
// When excludeSessionID is non-nil and positive, handoffs belonging to that
// session are skipped so a shutting-down session cannot wake itself.
func (r *OrchestrationRepo) ListHibernatedHandoffIDsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var excludeArg *int64
	if excludeSessionID != nil && *excludeSessionID > 0 {
		excludeArg = excludeSessionID
	}
	rows, err := q.Query(ctx, `
		SELECT DISTINCT h.id
		FROM handoffs h
		JOIN thread_participants tp ON tp.session_id = h.session_id
		JOIN threads t ON t.id = tp.thread_id
		WHERE tp.thread_id = $1
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		  AND h.state = 'hibernated'
		  AND ($2::bigint IS NULL OR h.session_id <> $2)
		ORDER BY h.id ASC
	`, threadID, excludeArg)
	if err != nil {
		return nil, fmt.Errorf("list hibernated handoffs for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan hibernated handoff id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ClaimHibernatedHandoffForLaunch atomically transitions a hibernated handoff
// to state = 'launch', preventing double spawns on concurrent message bursts.
func (r *OrchestrationRepo) ClaimHibernatedHandoffForLaunch(
	ctx context.Context,
	handoffID int64,
	dueAt time.Time,
) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'launch',
		    due_at = $2
		WHERE id = $1 AND state = 'hibernated'
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
	`, handoffID, dueAt).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrConflict
		}
		return domain.Handoff{}, fmt.Errorf("claim hibernated handoff %d for launch: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

// SetHandoffLaunchAction records the spawned successor action_id on a handoff
// already claimed in state = 'launch'.
func (r *OrchestrationRepo) SetHandoffLaunchAction(ctx context.Context, handoffID, actionID int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET action_id = $2
		WHERE id = $1 AND state = 'launch'
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
	`, handoffID, actionID).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrConflict
		}
		return domain.Handoff{}, fmt.Errorf("set launch action %d on handoff %d: %w", actionID, handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

// PostHandoffStageLines inserts a passive handoff lifecycle system line
// (event='invited', event_data.by='handoff') in every open, non-archived thread
// where predecessorSessionID participates alongside at least one other
// participant, without modifying threads.last_activity_at.
func (r *OrchestrationRepo) PostHandoffStageLines(
	ctx context.Context,
	predecessorSessionID int64,
	content string,
	eventData []byte,
	now time.Time,
) ([]domain.HandoffTransferredThread, error) {
	if predecessorSessionID <= 0 || strings.TrimSpace(content) == "" {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH target_threads AS (
			SELECT DISTINCT ON (tp.thread_id)
			       tp.thread_id, t.owner_user_id, t.team_id
			FROM thread_participants tp
			JOIN threads t ON t.id = tp.thread_id
			WHERE tp.session_id = $1
			  AND t.state = 'open'
			  AND t.archived_at IS NULL
			  AND EXISTS (
			      SELECT 1 FROM thread_participants other
			      WHERE other.thread_id = tp.thread_id
			        AND other.session_id IS DISTINCT FROM $1
			  )
			ORDER BY tp.thread_id ASC
		)
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			content, event, event_data, created_at
		)
		SELECT tt.thread_id, tt.owner_user_id, tt.team_id, 'system',
		       $2, 'invited', $3, $4
		FROM target_threads tt
		RETURNING thread_id, id
	`, predecessorSessionID, content, nullableJSON(eventData), now)
	if err != nil {
		return nil, fmt.Errorf("post handoff stage lines for session %d: %w", predecessorSessionID, err)
	}
	defer rows.Close()

	out := make([]domain.HandoffTransferredThread, 0)
	for rows.Next() {
		var tr domain.HandoffTransferredThread
		if err := rows.Scan(&tr.ThreadID, &tr.MessageID); err != nil {
			return nil, fmt.Errorf("scan handoff stage line: %w", err)
		}
		out = append(out, tr)
	}
	return out, rows.Err()
}

// HibernatedHandoffExists reports whether the session sleeps in a hibernated
// handoff.
func (r *OrchestrationRepo) HibernatedHandoffExists(ctx context.Context, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM handoffs WHERE session_id = $1 AND state = 'hibernated')
	`, sessionID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check hibernated handoff for session %d: %w", sessionID, err)
	}
	return exists, nil
}

// AbandonHibernatedHandoff cancels a sleep. Only a row still hibernated moves, so
// a wake-up that claimed it first is never undone: the caller learns it from the
// false answer and refuses the gesture.
func (r *OrchestrationRepo) AbandonHibernatedHandoff(ctx context.Context, sessionID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := domain.TruncateRunes(strings.TrimSpace(reason), 500)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    due_at = NULL,
		    abandoned_at = COALESCE(abandoned_at, $2),
		    seen_at = COALESCE(seen_at, $2),
		    reason = COALESCE(NULLIF($3, ''), NULLIF(reason, ''), 'sleep ended')
		WHERE session_id = $1
		  AND state = 'hibernated'
	`, sessionID, now, trimmed)
	if err != nil {
		return false, fmt.Errorf("abandon hibernated handoff of session %d: %w", sessionID, err)
	}
	return tag.RowsAffected() > 0, nil
}
