package postgres

// Handoff lifecycle: abandonment, silent cancellation, end recording
// and return/metadata queries.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

func (r *OrchestrationRepo) SetAbandonedHandoffSuccessor(ctx context.Context, handoffID, successorSessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE handoffs
		SET successor_session_id = $2
		WHERE id = $1 AND successor_session_id IS NULL
	`, handoffID, successorSessionID)
	if err != nil {
		return fmt.Errorf("set abandoned handoff %d successor %d: %w", handoffID, successorSessionID, err)
	}
	return nil
}

// AbandonHandoff transitions an active handoff (handoff_note or launch) to
// abandoned. An abandoned automatic relay then runs the auto handoff breaker:
// repeated failures suspend the session's automatic handoffs and tell its
// threads.
func (r *OrchestrationRepo) AbandonHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := strings.TrimSpace(reason)
	trimmed = domain.TruncateRunes(trimmed, 500)
	var (
		sessionID   int64
		triggerKind string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    reason = $2,
		    abandoned_at = $3,
		    due_at = NULL
		WHERE id = $1
		  AND state IN ('handoff_note', 'launch')
		RETURNING session_id, COALESCE(trigger_kind, 'manual')
	`, handoffID, nullableText(trimmed), now).Scan(&sessionID, &triggerKind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("abandon handoff %d: %w", handoffID, err)
	}
	if triggerKind == "auto" {
		if err := suspendAutoHandoffsAfterAbandon(ctx, q, sessionID, now); err != nil {
			return false, err
		}
	}
	return true, nil
}

// SilentlyCancelPendingHandoffNotes cancels any pending non-hibernated
// handoff_note handoffs for a session being terminated, setting seen_at so no
// "remains in place" operator alert is emitted.
func (r *OrchestrationRepo) SilentlyCancelPendingHandoffNotes(ctx context.Context, sessionID int64, reason string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		trimmed = "session ended"
	}
	trimmed = domain.TruncateRunes(trimmed, 500)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    due_at = NULL,
		    abandoned_at = COALESCE(abandoned_at, $2),
		    seen_at = COALESCE(seen_at, $2),
		    reason = COALESCE(NULLIF(reason, ''), $3)
		WHERE session_id = $1
		  AND state = 'handoff_note'
		  AND successor_session_id IS NULL
	`, sessionID, now, trimmed)
	if err != nil {
		return 0, fmt.Errorf("silently cancel handoff_note handoffs for session %d: %w", sessionID, err)
	}
	return tag.RowsAffected(), nil
}

// UpdateHandoffParameters replaces the JSONB parameters stored on a handoff row.
func (r *OrchestrationRepo) UpdateHandoffParameters(ctx context.Context, handoffID int64, paramsJSON []byte) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE handoffs
		SET parameters = $2
		WHERE id = $1
	`, handoffID, nullableJSON(paramsJSON))
	if err != nil {
		return fmt.Errorf("update handoff %d parameters: %w", handoffID, err)
	}
	return nil
}

// SetHandoffEnd records how the predecessor session was ended.
func (r *OrchestrationRepo) SetHandoffEnd(ctx context.Context, handoffID int64, endMode string, endActionID *int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE handoffs
		SET end_mode = $2,
		    end_action_id = $3
		WHERE id = $1
	`, handoffID, endMode, endActionID)
	if err != nil {
		return fmt.Errorf("set handoff %d end_mode %q: %w", handoffID, endMode, err)
	}
	return nil
}

// SetHandoffPendingEnd records wait_ends_at for a mid-turn predecessor awaiting gentle end.
func (r *OrchestrationRepo) SetHandoffPendingEnd(ctx context.Context, handoffID int64, since time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE handoffs
		SET wait_ends_at = $2
		WHERE id = $1 AND state = 'done' AND end_mode IS NULL
	`, handoffID, since)
	if err != nil {
		return fmt.Errorf("set handoff %d pending end: %w", handoffID, err)
	}
	return nil
}

// TakePendingHandoffEnd atomically claims a pending gentle end so only one
// caller proceeds to terminate or mark the predecessor.
func (r *OrchestrationRepo) TakePendingHandoffEnd(ctx context.Context, handoffID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET wait_ends_at = NULL
		WHERE id = $1
		  AND state = 'done'
		  AND end_mode IS NULL
		  AND wait_ends_at IS NOT NULL
	`, handoffID)
	if err != nil {
		return false, fmt.Errorf("take pending handoff %d end: %w", handoffID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// GetPendingEndHandoffBySession returns a completed handoff whose predecessor
// is waiting for gentle end (end_mode IS NULL AND wait_ends_at IS NOT NULL).
func (r *OrchestrationRepo) GetPendingEndHandoffBySession(ctx context.Context, sessionID int64) (domain.Handoff, error) {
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
		WHERE session_id = $1
		  AND state = 'done'
		  AND end_mode IS NULL
		  AND wait_ends_at IS NOT NULL
		ORDER BY id DESC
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
		return domain.Handoff{}, fmt.Errorf("get pending end handoff for session %d: %w", sessionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

// GetHandoffReturnTimestamp returns the timestamp of the successor's first
// non-system, non-deleted message posted at or after done_at, or nil if none.
func (r *OrchestrationRepo) GetHandoffReturnTimestamp(ctx context.Context, handoffID int64) (*time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ret *time.Time
	err := q.QueryRow(ctx, `
		SELECT MIN(m.created_at)
		FROM handoffs h
		JOIN messages m ON m.author_session = h.successor_session_id
		WHERE h.id = $1
		  AND h.state = 'done'
		  AND h.done_at IS NOT NULL
		  AND h.successor_session_id IS NOT NULL
		  AND m.kind IN ('message', 'request')
		  AND m.deleted_at IS NULL
		  AND m.created_at >= h.done_at
	`, handoffID).Scan(&ret)
	if err != nil {
		return nil, fmt.Errorf("get handoff %d return timestamp: %w", handoffID, err)
	}
	return ret, nil
}

// GetSuccessorRecentReturn returns (returnedAt, doneAt) for the latest completed
// handoff whose successor_session_id is sessionID. Used for the 30m AFTER_RETURN guard.
func (r *OrchestrationRepo) GetSuccessorRecentReturn(ctx context.Context, sessionID int64) (*time.Time, *time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		doneAt     *time.Time
		returnedAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT h.done_at,
		       (
		           SELECT MIN(m.created_at)
		           FROM messages m
		           WHERE m.author_session = h.successor_session_id
		             AND m.kind IN ('message', 'request')
		             AND m.deleted_at IS NULL
		             AND h.done_at IS NOT NULL
		             AND m.created_at >= h.done_at
		       ) AS returned_at
		FROM handoffs h
		WHERE h.successor_session_id = $1
		  AND h.state = 'done'
		ORDER BY h.id DESC
		LIMIT 1
	`, sessionID).Scan(&doneAt, &returnedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("get successor %d recent return: %w", sessionID, err)
	}
	return returnedAt, doneAt, nil
}

// ListSilentDoneHandoffsByOwner lists unseen completed handoffs whose done_at
// is strictly before cutoff and whose successor has not posted any message since.
func (r *OrchestrationRepo) ListSilentDoneHandoffsByOwner(ctx context.Context, ownerUserID int64, cutoff time.Time) ([]domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, h.state, h.requester_kind, h.requester_agent_id,
		       h.requester_session_id, h.requester_handle, h.requester_name, h.owner_user_id,
		       h.parameters, h.handoff_note, h.action_id, h.successor_session_id, h.end_mode,
		       h.end_action_id, h.reason, h.requested_at, h.due_at, h.deposited_at, h.done_at,
		       h.abandoned_at, h.seen_at, h.trigger_kind, h.trigger_context, h.trigger_threshold,
		       h.wait_ends_at, h.note_signal_bc_id, h.note_signal_acked_at, h.note_reminded_at
		FROM handoffs h
		WHERE h.owner_user_id = $1
		  AND h.state = 'done'
		  AND h.seen_at IS NULL
		  AND h.done_at IS NOT NULL
		  AND h.done_at < $2
		  AND h.successor_session_id IS NOT NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM messages m
		      WHERE m.author_session = h.successor_session_id
		        AND m.kind IN ('message', 'request')
		        AND m.deleted_at IS NULL
		        AND m.created_at >= h.done_at
		  )
		ORDER BY h.id ASC
	`, ownerUserID, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list silent done handoffs for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	var out []domain.Handoff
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
			return nil, fmt.Errorf("scan silent done handoff: %w", err)
		}
		fillHandoffNullables(&h, reqName, note, endMode, reason)
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetSessionLastSpawnAction returns the latest session spawn action that
// attached to sessionID, or nil if the session was not spawned by Odea. The
// spawn recorded on the session row is authoritative; the target_session_id
// fallback only serves sessions spawned before that golden source existed.
func (r *OrchestrationRepo) GetSessionLastSpawnAction(ctx context.Context, sessionID int64) (*domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var a domain.Action
	err := q.QueryRow(ctx, `
		SELECT a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		       a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		       a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		       a.requested_at, a.finished_at
		FROM sessions s
		JOIN actions a ON a.id = s.spawn_action_id
		               OR (s.spawn_action_id IS NULL AND a.target_session_id = s.id)
		WHERE s.id = $1
		  AND a.type IN ('agora/host.session.spawn', 'launch', 'spawn')
		ORDER BY a.id DESC
		LIMIT 1
	`, sessionID).Scan(
		&a.ID, &a.Type, &a.TargetSessionID, &a.TargetInstallationID, &a.TargetToolAccountID,
		&a.RequesterKind, &a.RequesterAgentID, &a.RequesterSessionID, &a.RequesterHandle,
		&a.OriginThreadID, &a.ParentActionID, &a.Depth, &a.State, &a.Parameters, &a.Result,
		&a.RequestedAt, &a.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get last spawn action for session %d: %w", sessionID, err)
	}
	return &a, nil
}

// GetSessionHandoffMetadata reads the measured model, reasoning level, and
// installation_id stored on a session row.
func (r *OrchestrationRepo) GetSessionHandoffMetadata(ctx context.Context, sessionID int64) (string, string, *int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		model          *string
		reasoning      *string
		installationID *int64
	)
	err := q.QueryRow(ctx, `
		SELECT model, reasoning, installation_id
		FROM sessions
		WHERE id = $1
	`, sessionID).Scan(&model, &reasoning, &installationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", nil, nil
		}
		return "", "", nil, fmt.Errorf("get session %d handoff metadata: %w", sessionID, err)
	}
	var m, rsn string
	if model != nil {
		m = strings.TrimSpace(*model)
	}
	if reasoning != nil {
		rsn = strings.TrimSpace(*reasoning)
	}
	return m, rsn, installationID, nil
}

// ListAliveSpawnedSessions returns still-alive child sessions spawned by
// sessionID or any ancestor in its relaunch_of lineage.
func (r *OrchestrationRepo) ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH RECURSIVE lineage(sid, depth) AS (
			SELECT id, 0 FROM sessions WHERE id = $1
			UNION
			SELECT s.relaunch_of, l.depth + 1
			FROM lineage l
			JOIN sessions s ON s.id = l.sid
			WHERE s.relaunch_of IS NOT NULL AND l.depth < 20
		)
		SELECT a.id, COALESCE(s.role, a.parameters->>'role', '') AS role,
		       COALESCE(s.code, '') AS code,
		       CASE
		           WHEN s.id IS NULL THEN 'pending'
		           WHEN EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state = 'hibernated') THEN 'hibernated'
		           WHEN ep.in_turn IS TRUE AND ep.expires_at > NOW() THEN 'working'
		           WHEN s.deliverer IS NULL OR s.deliverer = '' THEN 'unreachable'
		           ELSE 'idle'
		       END AS state,
		       pt.thread_id
		FROM actions a
		LEFT JOIN sessions s ON s.id = COALESCE(
			a.target_session_id,
			CASE WHEN (a.result->>'session_id') ~ '^[0-9]+$' THEN (a.result->>'session_id')::bigint END
		)
		LEFT JOIN ephemeral_session_presence ep ON ep.session_id = s.id
		LEFT JOIN LATERAL (
		    SELECT t.id AS thread_id
		    FROM thread_participants tp
		    JOIN threads t ON t.id = tp.thread_id
		    WHERE tp.session_id = s.id
		      AND t.state = 'open'
		      AND t.archived_at IS NULL
		    ORDER BY t.last_activity_at DESC
		    LIMIT 1
		) pt ON TRUE
		WHERE a.requester_session_id IN (SELECT sid FROM lineage)
		  AND a.type IN ('agora/host.session.spawn', 'launch', 'spawn')
		  AND a.state IN ('requested', 'in_progress', 'done')
		  AND (a.parameters->>'handoff_id' IS NULL OR a.parameters->>'handoff_id' = '')
		  AND (
		      (s.id IS NOT NULL AND s.ended_at IS NULL)
		      OR (s.id IS NULL AND a.state IN ('requested', 'in_progress'))
		  )
		ORDER BY a.id ASC
		LIMIT 20
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list alive spawned sessions for %d: %w", sessionID, err)
	}
	defer rows.Close()

	var out []domain.HandoffLaunchedSession
	for rows.Next() {
		var item domain.HandoffLaunchedSession
		if err := rows.Scan(&item.ActionID, &item.Role, &item.Code, &item.State, &item.PrimaryThreadID); err != nil {
			return nil, fmt.Errorf("scan alive spawned session: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
