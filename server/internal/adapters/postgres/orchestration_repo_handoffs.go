package postgres

// OrchestrationRepo handoffs: creation, reads by session, owner or action, note
// updates, auto-handoff guards and session breadcrumbs.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"time"
)

func (r *OrchestrationRepo) CreateHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	state := h.State
	if state == "" {
		state = domain.HandoffStateNote
	}
	triggerKind := h.TriggerKind
	if triggerKind == "" {
		triggerKind = "manual"
	}
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_agent_id,
			requester_session_id, requester_handle, requester_name, owner_user_id,
			parameters, handoff_note, action_id, reason, requested_at, due_at,
			trigger_kind, trigger_context, trigger_threshold
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
	`, h.SessionID, h.AgentID, state, h.RequesterKind, h.RequesterAgentID,
		h.RequesterSessionID, h.RequesterHandle, nullableText(h.RequesterName), h.OwnerUserID,
		nullableJSON(h.Parameters), nullableText(h.HandoffNote), h.ActionID, nullableText(h.Reason),
		h.RequestedAt, h.DueAt, triggerKind, h.TriggerContext, h.TriggerThreshold).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.Handoff{}, domain.ErrConflict
		}
		return domain.Handoff{}, fmt.Errorf("create handoff for session %d: %w", h.SessionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetHandoffByID(ctx context.Context, id int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_agent_id,
		       requester_session_id, requester_handle, requester_name, owner_user_id,
		       parameters, handoff_note, action_id, successor_session_id, end_mode,
		       end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		       abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		       wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
		FROM handoffs
		WHERE id = $1
	`, id).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("get handoff %d: %w", id, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetActiveHandoffBySession(ctx context.Context, sessionID int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_agent_id,
		       requester_session_id, requester_handle, requester_name, owner_user_id,
		       parameters, handoff_note, action_id, successor_session_id, end_mode,
		       end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		       abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		       wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
		FROM handoffs
		WHERE session_id = $1 AND state IN ('handoff_note', 'launch')
		LIMIT 1
	`, sessionID).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("get active handoff for session %d: %w", sessionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) ListHandoffsByOwner(ctx context.Context, ownerUserID int64, includeSeen bool, limit int) ([]domain.Handoff, error) {
	if limit <= 0 {
		limit = 50
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, h.state, h.requester_kind, h.requester_agent_id,
		       h.requester_session_id, h.requester_handle, h.requester_name, h.owner_user_id,
		       h.parameters, h.handoff_note, h.action_id, h.successor_session_id, h.end_mode,
		       h.end_action_id, h.reason, h.requested_at, h.due_at, h.deposited_at, h.done_at,
		       h.abandoned_at, h.seen_at, h.trigger_kind, h.trigger_context, h.trigger_threshold,
		       h.wait_ends_at, h.note_signal_bc_id, h.note_signal_acked_at, h.note_reminded_at
		FROM handoffs h
		JOIN agents a ON a.id = h.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE (h.owner_user_id = $1 OR m.owner_user_id = $1)
		  AND ($2::boolean OR h.seen_at IS NULL)
		ORDER BY h.requested_at DESC, h.id DESC
		LIMIT $3
	`, ownerUserID, includeSeen, limit)
	if err != nil {
		return nil, fmt.Errorf("list handoffs for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.Handoff, 0)
	for rows.Next() {
		var (
			h       domain.Handoff
			reqName *string
			note    *string
			endMode *string
			reason  *string
		)
		if err := rows.Scan(
			&h.ID, &h.SessionID, &h.AgentID, &h.State, &h.RequesterKind, &h.RequesterAgentID,
			&h.RequesterSessionID, &h.RequesterHandle, &reqName, &h.OwnerUserID,
			&h.Parameters, &note, &h.ActionID, &h.SuccessorSessionID, &endMode,
			&h.EndActionID, &reason, &h.RequestedAt, &h.DueAt, &h.DepositedAt, &h.DoneAt,
			&h.AbandonedAt, &h.SeenAt, &h.TriggerKind, &h.TriggerContext, &h.TriggerThreshold,
			&h.WaitEndsAt, &h.NoteSignalBCID, &h.NoteSignalAckedAt, &h.NoteRemindedAt,
		); err != nil {
			return nil, fmt.Errorf("scan handoff: %w", err)
		}
		fillHandoffNullables(&h, reqName, note, endMode, reason)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate handoffs: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) MarkHandoffSeen(ctx context.Context, handoffID int64, ownerUserID int64, seenAt time.Time) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs h
		SET seen_at = COALESCE(h.seen_at, $3)
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE h.id = $1
		  AND a.id = h.agent_id
		  AND (h.owner_user_id = $2 OR m.owner_user_id = $2)
		RETURNING h.id, h.session_id, h.agent_id, h.state, h.requester_kind, h.requester_agent_id,
		          h.requester_session_id, h.requester_handle, h.requester_name, h.owner_user_id,
		          h.parameters, h.handoff_note, h.action_id, h.successor_session_id, h.end_mode,
		          h.end_action_id, h.reason, h.requested_at, h.due_at, h.deposited_at, h.done_at,
		          h.abandoned_at, h.seen_at, h.trigger_kind, h.trigger_context, h.trigger_threshold,
		          h.wait_ends_at, h.note_signal_bc_id, h.note_signal_acked_at, h.note_reminded_at
	`, handoffID, ownerUserID, seenAt).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("mark handoff %d seen: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) UpdateHandoffNoteAndLaunch(ctx context.Context, handoffID int64, noteText string, actionID int64, depositedAt time.Time) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	newDueAt := depositedAt.Add(15 * time.Minute)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'launch',
		    handoff_note = $2,
		    action_id = $3,
		    deposited_at = $4,
		    due_at = $5
		WHERE id = $1 AND state = 'handoff_note'
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
	`, handoffID, noteText, actionID, depositedAt, newDueAt).Scan(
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
		return domain.Handoff{}, fmt.Errorf("update handoff %d note and launch: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetHandoffByActionID(ctx context.Context, actionID int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_agent_id,
		       requester_session_id, requester_handle, requester_name, owner_user_id,
		       parameters, handoff_note, action_id, successor_session_id, end_mode,
		       end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		       abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		       wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
		FROM handoffs
		WHERE action_id = $1
		ORDER BY id DESC
		LIMIT 1
	`, actionID).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("get handoff by action %d: %w", actionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetSessionAutoHandoffGuard(ctx context.Context, sessionID int64) (domain.AutoHandoffGuard, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.AutoHandoffGuard
	err := q.QueryRow(ctx, `
		SELECT (s.ended_at IS NOT NULL) AS session_ended,
		       COALESCE(s.auto_successor_excluded, FALSE) AS excluded,
		       EXISTS (
		           SELECT 1
		           FROM actions la
		           LEFT JOIN installations li ON li.id = la.target_installation_id
		           WHERE la.type IN ('agora/host.session.spawn', 'launch')
		             AND NOT (
		                 la.result IS NOT NULL
		                 AND length(btrim(COALESCE(la.result->>'session_id', ''))) > 0
		                 AND btrim(la.result->>'session_id') <> s.id::text
		             )
		             AND (
		                 btrim(COALESCE(la.result->>'session_id', '')) = s.id::text
		                 OR (
		                     length(btrim(COALESCE(s.session_key, ''))) > 0
		                     AND (
		                         btrim(COALESCE(la.result->>'session_key', '')) = btrim(s.session_key)
		                         OR btrim(COALESCE(la.parameters->>'session_key', '')) = btrim(s.session_key)
		                     )
		                     AND (
		                         li.machine_id = ag.machine_id
		                         OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = ag.machine_id)
		                     )
		                 )
		                 OR (
		                     la.target_session_id = s.id
		                     AND length(btrim(COALESCE(la.result->>'session_id', ''))) = 0
		                 )
		             )
		       ) AS launched_by_agora,
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id AND h.state IN ('handoff_note', 'launch')
		       ) AS has_active,
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'done'
		       ) AS already_relayed,
		       EXISTS (
		           SELECT 1 FROM actions a
		           WHERE a.target_session_id = s.id
		             AND a.type IN ('agora/session.terminate', 'terminate')
		             AND a.state IN ('requested', 'in_progress')
		       ) AS has_pending_terminate,
		       (
		           SELECT COUNT(*)::int
		           FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'abandoned' AND h.trigger_kind = 'auto'
		       ) AS abandoned_count,
		       (
		           SELECT MAX(h.abandoned_at)
		           FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'abandoned' AND h.trigger_kind = 'auto'
		       ) AS last_abandoned_at,
		       (
		           SELECT MAX(h.requested_at)
		           FROM handoffs h
		           WHERE h.trigger_kind = 'auto'
		       ) AS last_global_auto_at
		FROM sessions s
		JOIN agents ag ON ag.id = s.agent_id
		WHERE s.id = $1
	`, sessionID).Scan(
		&out.SessionEnded,
		&out.AutoSuccessorExcluded,
		&out.LaunchedByAgora,
		&out.HasActiveHandoff,
		&out.AlreadyRelayed,
		&out.HasPendingTerminate,
		&out.AbandonedCount,
		&out.LastAbandonedAt,
		&out.LastGlobalAutoAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AutoHandoffGuard{}, domain.ErrNotFound
		}
		return domain.AutoHandoffGuard{}, fmt.Errorf("get auto handoff guard for session %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) SetSessionAutoSuccessorExcluded(ctx context.Context, sessionID int64, excluded bool) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET auto_successor_excluded = $2
		WHERE id = $1
	`, sessionID, excluded); err != nil {
		return fmt.Errorf("set auto_successor_excluded for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) InsertSessionBreadcrumb(ctx context.Context, toAgent int64, toSession *int64, kind, line string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	line = domain.TruncateBreadcrumbLine(line)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, kind, line, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, toAgent, toSession, kind, line, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert session breadcrumb: %w", err)
	}
	return id, nil
}

func fillHandoffNullables(h *domain.Handoff, reqName, note, endMode, reason *string) {
	if reqName != nil {
		h.RequesterName = *reqName
	}
	if note != nil {
		h.HandoffNote = *note
	}
	if endMode != nil {
		h.EndMode = *endMode
	}
	if reason != nil {
		h.Reason = *reason
	}
}
