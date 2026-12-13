package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.HandoffRepository = (*OrchestrationRepo)(nil)

// CompleteHandoffAttachment atomically transitions a pending handoff to done,
// records successor_session_id and wait_ends_at for gentle predecessor shutdown,
// inherits lineage/role, transfers open thread participations, request_statuses,
// unread breadcrumbs, thread ownership/mandate, directed messages, liaisons,
// and announcement takes idempotently, and posts a relay system line in each
// newly joined open thread.
func (r *OrchestrationRepo) CompleteHandoffAttachment(
	ctx context.Context,
	handoffID, predecessorSessionID, successorAgentID, successorSessionID int64,
	relayContent string,
	relayEventData []byte,
	now time.Time,
) (bool, []domain.HandoffTransferredThread, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'done',
		    successor_session_id = $2,
		    done_at = $3,
		    due_at = NULL,
		    handoff_note = COALESCE(handoff_note, ''),
		    wait_ends_at = $3
		WHERE id = $1
		  AND state IN ('launch', 'handoff_note')
	`, handoffID, successorSessionID, now)
	if err != nil {
		return false, nil, fmt.Errorf("complete handoff %d attachment: %w", handoffID, err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil, nil
	}

	var predAgentID int64
	_ = q.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, predecessorSessionID).Scan(&predAgentID)
	interAgent := predAgentID > 0 && successorAgentID > 0 && predAgentID != successorAgentID

	// Link lineage and transfer role from predecessor to successor if needed.
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET relaunch_of = $1,
		    relaunch_state = 'restarted'
		WHERE id = $2
	`, predecessorSessionID, successorSessionID); err != nil {
		return false, nil, fmt.Errorf("set successor lineage %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}

	var predRole *string
	if err := q.QueryRow(ctx, `SELECT role FROM sessions WHERE id = $1`, predecessorSessionID).Scan(&predRole); err == nil && predRole != nil && strings.TrimSpace(*predRole) != "" {
		cleanRole := strings.TrimSpace(*predRole)
		_, _ = q.Exec(ctx, `UPDATE sessions SET role = NULL WHERE id = $1`, predecessorSessionID)
		_, _ = q.Exec(ctx, `
			UPDATE sessions
			SET role = $1
			WHERE id = $2
			  AND (role IS NULL OR btrim(role) = '')
			  AND NOT EXISTS (
			      SELECT 1 FROM sessions other
			      WHERE other.agent_id = sessions.agent_id
			        AND other.id NOT IN ($2, $3)
			        AND other.ended_at IS NULL
			        AND lower(btrim(COALESCE(other.role, ''))) = lower($1)
			  )
		`, cleanRole, successorSessionID, predecessorSessionID)
	}

	// Collect all open, non-archived threads where the predecessor participates,
	// preserving the predecessor's reads_from reading floor as-is so the
	// successor retains access to full thread history and open requests.
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (tp.thread_id)
		       tp.thread_id, tp.role, t.owner_user_id, t.team_id,
		       COALESCE(tp.reads_from, 0) AS reads_from,
		       t.created_by, t.created_session,
		       t.mandate_holder, t.mandate_session,
		       EXISTS (
		           SELECT 1 FROM thread_participants other
		           WHERE other.thread_id = tp.thread_id
		             AND other.agent_id = $2
		             AND other.session_id IS DISTINCT FROM $1
		       ) AS pred_agent_still_in
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		WHERE tp.session_id = $1
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		ORDER BY tp.thread_id ASC, tp.id DESC
	`, predecessorSessionID, predAgentID)
	if err != nil {
		return false, nil, fmt.Errorf("list predecessor %d open threads for handoff %d: %w", predecessorSessionID, handoffID, err)
	}
	type openThread struct {
		threadID         int64
		role             string
		ownerID          *int64
		teamID           *int64
		readsFrom        int64
		createdBy        int64
		createdSession   *int64
		mandateHolder    *int64
		mandateSession   *int64
		predAgentStillIn bool
	}
	var threads []openThread
	for rows.Next() {
		var ot openThread
		if err := rows.Scan(
			&ot.threadID, &ot.role, &ot.ownerID, &ot.teamID, &ot.readsFrom,
			&ot.createdBy, &ot.createdSession, &ot.mandateHolder, &ot.mandateSession,
			&ot.predAgentStillIn,
		); err != nil {
			rows.Close()
			return false, nil, fmt.Errorf("scan predecessor open thread: %w", err)
		}
		if strings.TrimSpace(ot.role) == "" {
			ot.role = "member"
		}
		threads = append(threads, ot)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, nil, fmt.Errorf("iterate predecessor open threads: %w", err)
	}
	rows.Close()

	// Forward inbox cursors so the successor never replays already-seen items.
	// On cross-agent handoffs, keep the lower breadcrumb cursor so unread
	// breadcrumbs transferred below are not skipped.
	if interAgent {
		if _, err := q.Exec(ctx, `
			UPDATE sessions s
			SET inbox_msg_cursor = GREATEST(COALESCE(s.inbox_msg_cursor, 0), COALESCE(pred.inbox_msg_cursor, 0)),
			    inbox_bc_cursor = LEAST(COALESCE(s.inbox_bc_cursor, 0), COALESCE(pred.inbox_bc_cursor, 0))
			FROM sessions pred
			WHERE s.id = $1 AND pred.id = $2
		`, successorSessionID, predecessorSessionID); err != nil {
			return false, nil, fmt.Errorf("forward inter-agent inbox cursors %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
	} else {
		if _, err := q.Exec(ctx, `
			UPDATE sessions s
			SET inbox_msg_cursor = GREATEST(COALESCE(s.inbox_msg_cursor, 0), COALESCE(pred.inbox_msg_cursor, 0)),
			    inbox_bc_cursor = GREATEST(COALESCE(s.inbox_bc_cursor, 0), COALESCE(pred.inbox_bc_cursor, 0))
			FROM sessions pred
			WHERE s.id = $1 AND pred.id = $2
		`, successorSessionID, predecessorSessionID); err != nil {
			return false, nil, fmt.Errorf("forward inbox cursors %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
	}

	transferred := make([]domain.HandoffTransferredThread, 0, len(threads))
	for _, ot := range threads {
		rights := domain.DecideHandoffThreadRights(domain.HandoffThreadRightsInput{
			PredecessorAgentID:   predAgentID,
			PredecessorSessionID: predecessorSessionID,
			SuccessorAgentID:     successorAgentID,
			PredecessorRole:      ot.role,
			CreatedBy:            ot.createdBy,
			CreatedSession:       ot.createdSession,
			MandateHolder:        ot.mandateHolder,
			MandateSession:       ot.mandateSession,
			PredecessorStillIn:   ot.predAgentStillIn,
		})
		succRole := ot.role
		if rights.TransferCreator {
			succRole = string(domain.ParticipantRoleCreator)
		}
		// Preserve creator role even if the successor already joined as member.
		if succRole == string(domain.ParticipantRoleCreator) {
			if _, err := q.Exec(ctx, `
				UPDATE thread_participants
				SET role = 'creator'
				WHERE thread_id = $1 AND agent_id = $2 AND session_id = $3
			`, ot.threadID, successorAgentID, successorSessionID); err != nil {
				return false, nil, fmt.Errorf("promote successor role on thread %d: %w", ot.threadID, err)
			}
		}
		insTag, err := q.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
			VALUES ($1, $2, $3, $4, $5, NULL, $6)
			ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
		`, ot.threadID, successorAgentID, successorSessionID, succRole, now, ot.readsFrom)
		if err != nil {
			return false, nil, fmt.Errorf("transfer thread %d to successor %d: %w", ot.threadID, successorSessionID, err)
		}
		if rights.TransferCreator {
			if _, err := q.Exec(ctx, `
				UPDATE threads
				SET created_by = $2, created_session = $3
				WHERE id = $1
			`, ot.threadID, successorAgentID, successorSessionID); err != nil {
				return false, nil, fmt.Errorf("transfer thread %d created_by %d -> %d: %w", ot.threadID, predecessorSessionID, successorSessionID, err)
			}
		}
		if rights.TransferMandate {
			if _, err := q.Exec(ctx, `
				UPDATE threads
				SET mandate_holder = $2, mandate_session = $3
				WHERE id = $1
			`, ot.threadID, successorAgentID, successorSessionID); err != nil {
				return false, nil, fmt.Errorf("transfer thread %d mandate_holder %d -> %d: %w", ot.threadID, predecessorSessionID, successorSessionID, err)
			}
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
			SELECT $1, tr.thread_id, tr.received_upto, tr.received_at, tr.mode
			FROM thread_receipts tr
			WHERE tr.session_id = $2
			  AND tr.thread_id = $3
			ON CONFLICT (session_id, thread_id) DO UPDATE
			SET received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto),
			    received_at = CASE
			        WHEN EXCLUDED.received_upto > thread_receipts.received_upto THEN EXCLUDED.received_at
			        ELSE thread_receipts.received_at
			    END,
			    mode = CASE
			        WHEN EXCLUDED.received_upto > thread_receipts.received_upto THEN EXCLUDED.mode
			        ELSE thread_receipts.mode
			    END
		`, successorSessionID, predecessorSessionID, ot.threadID); err != nil {
			return false, nil, fmt.Errorf("copy thread receipt %d to successor %d: %w", ot.threadID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			DELETE FROM thread_participants
			WHERE thread_id = $1 AND session_id = $2
		`, ot.threadID, predecessorSessionID); err != nil {
			return false, nil, fmt.Errorf("remove predecessor %d from thread %d: %w", predecessorSessionID, ot.threadID, err)
		}

		var msgID int64
		// The line is only useful to another participant, and a handoff is no
		// activity of the thread: last_activity_at stays as it is.
		if insTag.RowsAffected() > 0 && strings.TrimSpace(relayContent) != "" {
			err := q.QueryRow(ctx, `
				INSERT INTO messages (
					thread_id, owner_user_id, team_id, kind,
					content, event, event_data, created_at
				)
				SELECT $1, $2, $3, 'system', $4, 'invited', $5, $6
				WHERE EXISTS (
					SELECT 1 FROM thread_participants tp
					WHERE tp.thread_id = $1 AND tp.session_id IS DISTINCT FROM $7
				)
				RETURNING id
			`, ot.threadID, ot.ownerID, ot.teamID, relayContent, nullableJSON(relayEventData), now, successorSessionID).Scan(&msgID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return false, nil, fmt.Errorf("insert handoff relay message for thread %d: %w", ot.threadID, err)
			}
		}
		transferred = append(transferred, domain.HandoffTransferredThread{
			ThreadID:  ot.threadID,
			MessageID: msgID,
		})
	}

	// Transfer request_statuses for open, non-archived threads (deduplicating any
	// row the successor already holds to respect ux_request_statuses_scope).
	if _, err := q.Exec(ctx, `
		DELETE FROM request_statuses rs
		WHERE rs.session_id = $1
		  AND rs.message_id IN (
		      SELECT m.id FROM messages m
		      JOIN threads t ON t.id = m.thread_id
		      WHERE t.state = 'open' AND t.archived_at IS NULL
		  )
		  AND EXISTS (
		      SELECT 1 FROM request_statuses ex
		      WHERE ex.message_id = rs.message_id
		        AND ex.agent_id = $2
		        AND COALESCE(ex.session_id, 0) = $3
		  )
	`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return false, nil, fmt.Errorf("deduplicate request_statuses %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE request_statuses
		SET agent_id = $2,
		    session_id = $3
		WHERE session_id = $1
		  AND message_id IN (
		      SELECT m.id FROM messages m
		      JOIN threads t ON t.id = m.thread_id
		      WHERE t.state = 'open' AND t.archived_at IS NULL
		  )
	`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return false, nil, fmt.Errorf("transfer request_statuses %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}

	// Transfer unread breadcrumbs, thread ownership/mandate, directed messages,
	// and (for same-agent handoffs) active liaisons and announcement takes.
	if interAgent {
		if _, err := q.Exec(ctx, `
			UPDATE breadcrumbs
			SET to_agent = $2, to_session = $3
			WHERE to_session = $1 AND received_at IS NULL
		`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer unread breadcrumbs %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET created_by = $2, created_session = $3
			WHERE created_session = $1 AND state = 'open' AND archived_at IS NULL
		`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer thread created_by %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET mandate_holder = $2, mandate_session = $3
			WHERE mandate_session = $1 AND state = 'open' AND archived_at IS NULL
		`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer thread mandate_holder %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE messages
			SET for_agent = $2, for_session = $3
			WHERE for_session = $1
		`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer messages for_agent/for_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		// A team thread admits an agent by name: the successor, another agent of the same
		// machine, is admitted where the predecessor was.
		if _, err := q.Exec(ctx, `
			INSERT INTO thread_agent_grants (thread_id, agent_id, granted_by, granted_at)
			SELECT g.thread_id, $2, g.granted_by, $4
			FROM thread_agent_grants g
			JOIN threads t ON t.id = g.thread_id AND t.state = 'open' AND t.archived_at IS NULL
			JOIN thread_participants tp ON tp.thread_id = g.thread_id AND tp.session_id = $3
			WHERE g.agent_id = $1 AND g.revoked_at IS NULL
			ON CONFLICT (thread_id, agent_id) WHERE revoked_at IS NULL DO NOTHING
		`, predAgentID, successorAgentID, successorSessionID, now); err != nil {
			return false, nil, fmt.Errorf("transfer thread grants %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
	} else {
		if _, err := q.Exec(ctx, `
			UPDATE breadcrumbs
			SET to_session = $2
			WHERE to_session = $1 AND received_at IS NULL
		`, predecessorSessionID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer unread breadcrumbs %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET created_session = $2
			WHERE created_session = $1
		`, predecessorSessionID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer thread created_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET mandate_session = $2
			WHERE mandate_session = $1
		`, predecessorSessionID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer thread mandate_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE messages
			SET for_session = $2
			WHERE for_session = $1
		`, predecessorSessionID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer messages for_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE availabilities
			SET liaison_session_id = $2
			WHERE liaison_session_id = $1 AND revoked_at IS NULL
		`, predecessorSessionID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer availabilities liaison_session_id %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE announcement_takes
			SET session_id = $2
			WHERE session_id = $1 AND released_at IS NULL
		`, predecessorSessionID, successorSessionID); err != nil {
			return false, nil, fmt.Errorf("transfer announcement_takes session_id %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
	}

	return true, transferred, nil
}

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
		       wait_ends_at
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
		&out.WaitEndsAt,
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
		       h.wait_ends_at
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
			&h.WaitEndsAt,
		); err != nil {
			return nil, fmt.Errorf("scan silent done handoff: %w", err)
		}
		fillHandoffNullables(&h, reqName, note, endMode, reason)
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetSessionLastSpawnAction returns the latest session spawn action that
// attached to sessionID, or nil if the session was not spawned by Agora.
func (r *OrchestrationRepo) GetSessionLastSpawnAction(ctx context.Context, sessionID int64) (*domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var a domain.Action
	err := q.QueryRow(ctx, `
		SELECT id, type, target_session_id, target_installation_id, target_tool_account_id,
		       requester_kind, requester_agent_id, requester_session_id, requester_handle,
		       origin_thread_id, parent_action_id, depth, state, parameters, result,
		       requested_at, finished_at
		FROM actions
		WHERE target_session_id = $1
		  AND type IN ('agora/host.session.spawn', 'launch', 'spawn')
		ORDER BY id DESC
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
		SELECT a.id, COALESCE(s.role, a.parameters->>'role', '') AS role
		FROM actions a
		LEFT JOIN sessions s ON s.id = COALESCE(
			a.target_session_id,
			CASE WHEN (a.result->>'session_id') ~ '^[0-9]+$' THEN (a.result->>'session_id')::bigint END
		)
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
		if err := rows.Scan(&item.ActionID, &item.Role); err != nil {
			return nil, fmt.Errorf("scan alive spawned session: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// threadReadOutsideSQL is true when someone else than the owner may read the
// thread: a team, a guest (an access not revoked can be extended), or another
// human, themselves or through an agent.
func threadReadOutsideSQL(thread, owner string) string {
	return `(
		           ` + thread + `.scope = 'team'
		           OR ` + thread + `.owner_user_id IS DISTINCT FROM ` + owner + `
		           OR EXISTS (
		               SELECT 1 FROM gateways gw
		               WHERE gw.thread_id = ` + thread + `.id AND gw.revoked_at IS NULL
		           )
		           OR EXISTS (
		               SELECT 1 FROM thread_participants op
		               JOIN agents oa ON oa.id = op.agent_id
		               JOIN machines om ON om.id = oa.machine_id
		               WHERE op.thread_id = ` + thread + `.id
		                 AND (oa.agent_type IN ('invite', 'guest')
		                      OR COALESCE(oa.user_id, om.owner_user_id) IS DISTINCT FROM ` + owner + `)
		           )
		       )`
}

// BuildSessionThreadInventory builds the structured open-thread inventory for
// sessionID (goals, participants, open requests, active wake-ups, pinned docs,
// and active docs), sorted from most recently active to oldest.
func (r *OrchestrationRepo) BuildSessionThreadInventory(
	ctx context.Context,
	sessionID, agentID int64,
	now time.Time,
) ([]domain.HandoffThreadInventory, error) {
	q := QuerierFromContext(ctx, r.pool)

	// 1. Collect open, non-archived threads where sessionID participates at session level.
	tRows, err := q.Query(ctx, `
		SELECT DISTINCT ON (t.id)
		       t.id, t.subject, COALESCE(t.goal, ''), t.goal_reviewed_at, t.created_at, t.last_activity_at,
		       COALESCE(tp.reads_from, 0),
		       `+threadReadOutsideSQL("t", "me.owner_user_id")+`
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		JOIN agents ag ON ag.id = tp.agent_id
		JOIN machines me ON me.id = ag.machine_id
		WHERE tp.session_id = $1
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		ORDER BY t.id, tp.id DESC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list open threads for inventory of session %d: %w", sessionID, err)
	}
	type threadSeed struct {
		id             int64
		subject        string
		goal           string
		goalReviewedAt *time.Time
		createdAt      time.Time
		lastActivityAt time.Time
		readsFrom      int64
		outside        bool
	}
	var seeds []threadSeed
	for tRows.Next() {
		var s threadSeed
		if err := tRows.Scan(&s.id, &s.subject, &s.goal, &s.goalReviewedAt, &s.createdAt, &s.lastActivityAt, &s.readsFrom, &s.outside); err != nil {
			tRows.Close()
			return nil, fmt.Errorf("scan inventory thread seed: %w", err)
		}
		seeds = append(seeds, s)
	}
	if err := tRows.Err(); err != nil {
		tRows.Close()
		return nil, fmt.Errorf("iterate inventory thread seeds: %w", err)
	}
	tRows.Close()

	if len(seeds) == 0 {
		return nil, nil
	}

	// Collect session lineage for attributing outgoing requests.
	lineage := map[int64]bool{sessionID: true}
	if lRows, lErr := q.Query(ctx, `
		WITH RECURSIVE lin(sid, depth) AS (
			SELECT id, 0 FROM sessions WHERE id = $1
			UNION
			SELECT s.relaunch_of, l.depth + 1
			FROM lin l
			JOIN sessions s ON s.id = l.sid
			WHERE s.relaunch_of IS NOT NULL AND l.depth < 20
		)
		SELECT sid FROM lin
	`, sessionID); lErr == nil {
		for lRows.Next() {
			var sid int64
			if lRows.Scan(&sid) == nil {
				lineage[sid] = true
			}
		}
		lRows.Close()
	}

	out := make([]domain.HandoffThreadInventory, 0, len(seeds))
	for _, s := range seeds {
		la := s.lastActivityAt.UTC()
		inv := domain.HandoffThreadInventory{
			ID:             s.id,
			Subject:        s.subject,
			LastActivityAt: &la,
			ActivityLabel:  la.Format("02/01 15:04 UTC"),
			Goal:           strings.TrimSpace(s.goal),
			Outside:        s.outside,
		}

		// Participants & alone check.
		pRows, pErr := q.Query(ctx, `
			SELECT tp.agent_id, tp.session_id, a.name, COALESCE(m.name, ''),
			       COALESCE(sess.role, '')
			FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			LEFT JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions sess ON sess.id = tp.session_id
			WHERE tp.thread_id = $1
			ORDER BY tp.id ASC
		`, s.id)
		if pErr == nil {
			var others []string
			for pRows.Next() {
				var (
					pAgentID   int64
					pSessionID *int64
					aName      string
					mName      string
					sRole      string
				)
				if pRows.Scan(&pAgentID, &pSessionID, &aName, &mName, &sRole) != nil {
					continue
				}
				if pAgentID == agentID && pSessionID != nil && *pSessionID == sessionID {
					continue
				}
				handle := aName
				if mName != "" {
					handle = aName + "@" + mName
				}
				if pSessionID != nil && strings.TrimSpace(sRole) != "" {
					handle = handle + "#" + strings.TrimSpace(sRole)
				}
				others = append(others, handle)
			}
			pRows.Close()
			inv.Participants = others
			inv.Alone = len(others) == 0
		}

		// Open requests (for me and from my lineage).
		rRows, rErr := q.Query(ctx, `
			SELECT m.id, m.author_session,
			       COALESCE(a.name || CASE WHEN mach.name IS NOT NULL AND mach.name <> '' THEN '@' || mach.name ELSE '' END, 'Agora') AS author_handle,
			       rs.agent_id, rs.session_id, rs.started_at, rs.received_at,
			       COALESCE(ta.name || CASE WHEN tmach.name IS NOT NULL AND tmach.name <> '' THEN '@' || tmach.name ELSE '' END, '?') AS target_handle
			FROM messages m
			JOIN request_statuses rs ON rs.message_id = m.id
			LEFT JOIN agents a ON a.id = m.author_agent
			LEFT JOIN machines mach ON mach.id = a.machine_id
			LEFT JOIN agents ta ON ta.id = rs.agent_id
			LEFT JOIN machines tmach ON tmach.id = ta.machine_id
			WHERE m.thread_id = $1
			  AND m.kind = 'request'
			  AND m.id >= $2
			  AND m.deleted_at IS NULL
			  AND m.withdrawn_at IS NULL
			  AND rs.done_at IS NULL
			ORDER BY m.id DESC
			LIMIT 40
		`, s.id, s.readsFrom)
		if rErr == nil {
			fromMeByMsg := make(map[int64][]string)
			var fromMeOrder []int64
			forMeSeen := make(map[int64]bool)
			for rRows.Next() {
				var (
					msgID        int64
					authorSess   *int64
					authorHandle string
					rsAgentID    int64
					rsSessionID  *int64
					startedAt    *time.Time
					receivedAt   *time.Time
					targetHandle string
				)
				if rRows.Scan(&msgID, &authorSess, &authorHandle, &rsAgentID, &rsSessionID, &startedAt, &receivedAt, &targetHandle) != nil {
					continue
				}
				if rsAgentID == agentID && (rsSessionID == nil || *rsSessionID == sessionID) && !forMeSeen[msgID] {
					forMeSeen[msgID] = true
					st := "open"
					if startedAt != nil {
						st = "in_progress"
					} else if receivedAt != nil {
						st = "received"
					}
					inv.RequestsForMe = append(inv.RequestsForMe, domain.HandoffRequestSummary{
						ID:    msgID,
						From:  authorHandle,
						State: st,
					})
				}
				if authorSess != nil && lineage[*authorSess] {
					if _, exists := fromMeByMsg[msgID]; !exists {
						fromMeOrder = append(fromMeOrder, msgID)
					}
					fromMeByMsg[msgID] = append(fromMeByMsg[msgID], targetHandle)
				}
			}
			rRows.Close()
			for _, msgID := range fromMeOrder {
				inv.RequestsFromMe = append(inv.RequestsFromMe, domain.HandoffRequestSummary{
					ID:        msgID,
					WaitingOn: fromMeByMsg[msgID],
				})
			}
		}

		// Active scheduled wake-ups.
		wRows, wErr := q.Query(ctx, `
			SELECT number, body, next_fire_at, interval_seconds, days
			FROM wakeups
			WHERE thread_id = $1 AND state = 'active'
			ORDER BY number ASC
		`, s.id)
		if wErr == nil {
			for wRows.Next() {
				var (
					num         int
					body        string
					nextFireAt  *time.Time
					intervalSec *int
					days        *string
				)
				if wRows.Scan(&num, &body, &nextFireAt, &intervalSec, &days) != nil {
					continue
				}
				nextLabel := "?"
				if nextFireAt != nil {
					nextLabel = nextFireAt.UTC().Format("02/01 15:04 UTC")
				}
				cadence := "once"
				if intervalSec != nil && *intervalSec > 0 {
					if *intervalSec%3600 == 0 {
						cadence = fmt.Sprintf("every %dh", *intervalSec/3600)
					} else {
						cadence = fmt.Sprintf("every %dm", *intervalSec/60)
					}
				} else if days != nil && strings.TrimSpace(*days) != "" {
					cadence = "days " + strings.TrimSpace(*days)
				}
				inv.Wakeups = append(inv.Wakeups, domain.HandoffWakeupSummary{
					Number:   num,
					NextFire: nextLabel,
					Cadence:  cadence,
					Text:     body,
				})
			}
			wRows.Close()
		}

		// Pinned documents / decks (per-thread pin in deck_threads).
		pinnedDeckIDs := make(map[int64]bool)
		pinRows, pinErr := q.Query(ctx, `
			SELECT d.id, d.title, d.round, doc.id
			FROM deck_threads dt
			JOIN decks d ON d.id = dt.deck_id
			LEFT JOIN LATERAL (
				SELECT id FROM documents
				WHERE deck_id = d.id AND archived_at IS NULL
				ORDER BY id DESC LIMIT 1
			) doc ON true
			WHERE dt.thread_id = $1
			  AND COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN d.pinned_at END) IS NOT NULL
			  AND d.archived_at IS NULL
			ORDER BY COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN d.pinned_at END) DESC, d.id DESC
		`, s.id)
		if pinErr == nil {
			for pinRows.Next() {
				var (
					deckID int64
					title  string
					round  int
					docID  *int64
				)
				if pinRows.Scan(&deckID, &title, &round, &docID) != nil {
					continue
				}
				pinnedDeckIDs[deckID] = true
				if round < 1 {
					round = 1
				}
				if docID != nil {
					inv.PinnedDocs = append(inv.PinnedDocs, domain.HandoffDocSummary{
						ID:      *docID,
						Kind:    "doc",
						Title:   title,
						Version: round,
					})
				} else {
					inv.PinnedDocs = append(inv.PinnedDocs, domain.HandoffDocSummary{
						ID:      deckID,
						Kind:    "deck",
						Title:   title,
						Version: round,
					})
				}
			}
			pinRows.Close()
		}

		// Active non-pinned documents and decision decks (including attached decks).
		dRows, dErr := q.Query(ctx, `
			SELECT doc.id, doc.title, doc.deck_id, COALESCE(d.audience, 'human')
			FROM documents doc
			LEFT JOIN decks d ON d.id = doc.deck_id
			LEFT JOIN deck_threads dt ON dt.deck_id = doc.deck_id AND dt.thread_id = $1
			WHERE (doc.thread_id = $1 OR dt.thread_id = $1)
			  AND doc.archived_at IS NULL
			  AND (d.id IS NULL OR d.archived_at IS NULL)
			ORDER BY doc.id DESC
			LIMIT 8
		`, s.id)
		if dErr == nil {
			for dRows.Next() {
				var (
					docID    int64
					title    string
					deckID   *int64
					audience string
				)
				if dRows.Scan(&docID, &title, &deckID, &audience) != nil {
					continue
				}
				if deckID != nil && pinnedDeckIDs[*deckID] {
					continue
				}
				kind := "doc"
				if audience == "agents" {
					kind = "note"
				}
				inv.ActiveDocs = append(inv.ActiveDocs, domain.HandoffDocSummary{
					ID:    docID,
					Kind:  kind,
					Title: title,
				})
			}
			dRows.Close()
		}
		dkRows, dkErr := q.Query(ctx, `
			SELECT d.id, d.title
			FROM deck_threads dt
			JOIN decks d ON d.id = dt.deck_id
			WHERE dt.thread_id = $1
			  AND d.archived_at IS NULL
			  AND COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN d.pinned_at END) IS NULL
			  AND d.nature = 'decide'
			ORDER BY d.id DESC
			LIMIT 8
		`, s.id)
		if dkErr == nil {
			for dkRows.Next() {
				var (
					deckID int64
					title  string
				)
				if dkRows.Scan(&deckID, &title) != nil {
					continue
				}
				inv.ActiveDocs = append(inv.ActiveDocs, domain.HandoffDocSummary{
					ID:    deckID,
					Kind:  "deck",
					Title: title,
				})
			}
			dkRows.Close()
		}

		// Unarchived attachments on the thread (most recent first).
		attRows, attErr := q.Query(ctx, `
			SELECT id, name, content_type, size_bytes, message_id
			FROM attachments
			WHERE thread_id = $1
			  AND archived_at IS NULL
			ORDER BY id DESC
			LIMIT 20
		`, s.id)
		if attErr == nil {
			for attRows.Next() {
				var att domain.HandoffAttachment
				if attRows.Scan(&att.ID, &att.Name, &att.ContentType, &att.SizeBytes, &att.MessageID) != nil {
					continue
				}
				inv.Attachments = append(inv.Attachments, att)
			}
			attRows.Close()
		}

		// Goal staleness: single source of truth (goal_reviewed_at) and pure domain rule.
		if reviewedAt := domain.GoalReviewedAt(inv.Goal, s.goalReviewedAt, s.createdAt); reviewedAt != nil {
			var msgsSince int
			_ = q.QueryRow(ctx, `
				SELECT COUNT(*)::int
				FROM messages
				WHERE thread_id = $1
				  AND created_at > $2
				  AND kind <> 'system'
				  AND deleted_at IS NULL
				  AND archived_at IS NULL
			`, s.id, *reviewedAt).Scan(&msgsSince)
			inv.GoalDate = domain.GoalShortDate(reviewedAt)
			inv.GoalStale = domain.GoalIsStale(inv.Goal, reviewedAt, msgsSince, now)
		}

		out = append(out, inv)
	}

	return domain.SortHandoffThreads(out), nil
}

// ListRecentThreadMessages fetches the latest perThread non-system, non-deleted
// messages for each thread (up to HandoffLastThreadsMax + 1 threads), ordered
// oldest-to-newest within each thread.
func (r *OrchestrationRepo) ListRecentThreadMessages(
	ctx context.Context,
	sessionID int64,
	threadIDs []int64,
	perThread int,
) (map[int64][]domain.HandoffRecentMessage, error) {
	if len(threadIDs) == 0 || perThread <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	limit := len(threadIDs)
	if limit > domain.HandoffLastThreadsMax+1 {
		limit = domain.HandoffLastThreadsMax + 1
	}
	out := make(map[int64][]domain.HandoffRecentMessage, limit)
	for _, tid := range threadIDs[:limit] {
		rows, err := q.Query(ctx, `
			SELECT m.id, m.created_at, COALESCE(a.name, '?'), COALESCE(s.role, ''), m.content
			FROM messages m
			LEFT JOIN agents a ON a.id = m.author_agent
			LEFT JOIN sessions s ON s.id = m.author_session
			WHERE m.thread_id = $1
			  AND m.kind IN ('message', 'request')
			  AND m.deleted_at IS NULL
			  AND m.id >= COALESCE((
			      SELECT tp.reads_from FROM thread_participants tp
			      WHERE tp.thread_id = $1 AND tp.session_id = $3
			      ORDER BY tp.id DESC
			      LIMIT 1
			  ), 0)
			ORDER BY m.id DESC
			LIMIT $2
		`, tid, perThread, sessionID)
		if err != nil {
			return nil, fmt.Errorf("list recent messages for thread %d: %w", tid, err)
		}
		var desc []domain.HandoffRecentMessage
		for rows.Next() {
			var (
				id        int64
				createdAt time.Time
				name      string
				role      string
				content   string
			)
			if err := rows.Scan(&id, &createdAt, &name, &role, &content); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan recent message for thread %d: %w", tid, err)
			}
			author := name
			if strings.TrimSpace(role) != "" {
				author = fmt.Sprintf(`%s "%s"`, name, strings.TrimSpace(role))
			}
			desc = append(desc, domain.HandoffRecentMessage{
				ID:        id,
				TimeLabel: createdAt.UTC().Format("02/01 15:04"),
				Author:    author,
				Text:      content,
			})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate recent messages for thread %d: %w", tid, err)
		}
		rows.Close()

		// Reverse to oldest-to-newest.
		for i, j := 0, len(desc)-1; i < j; i, j = i+1, j-1 {
			desc[i], desc[j] = desc[j], desc[i]
		}
		if len(desc) > 0 {
			msgIDs := make([]int64, len(desc))
			for i := range desc {
				msgIDs[i] = desc[i].ID
			}
			fRows, fErr := q.Query(ctx, `
				SELECT src.message_id, att.id, att.name, att.content_type, att.size_bytes
				FROM (
					SELECT mf.message_id, mf.attachment_id, mf.position
					FROM message_files mf
					WHERE mf.message_id = ANY($1::bigint[])
					UNION ALL
					SELECT a.message_id, a.id AS attachment_id, 1000000 AS position
					FROM attachments a
					WHERE a.message_id = ANY($1::bigint[])
					  AND NOT EXISTS (
						SELECT 1 FROM message_files mf
						WHERE mf.message_id = a.message_id AND mf.attachment_id = a.id
					  )
				) src
				JOIN attachments att ON att.id = src.attachment_id
				WHERE att.archived_at IS NULL
				ORDER BY src.message_id ASC, src.position ASC, att.id ASC
			`, msgIDs)
			if fErr == nil {
				byMsg := make(map[int64][]domain.HandoffAttachment)
				for fRows.Next() {
					var (
						mid int64
						att domain.HandoffAttachment
					)
					if fRows.Scan(&mid, &att.ID, &att.Name, &att.ContentType, &att.SizeBytes) != nil {
						continue
					}
					m := mid
					att.MessageID = &m
					byMsg[mid] = append(byMsg[mid], att)
				}
				fRows.Close()
				for i := range desc {
					if atts := byMsg[desc[i].ID]; len(atts) > 0 {
						desc[i].Attachments = atts
					}
				}
			}
			out[tid] = desc
		}
	}
	return out, nil
}

// unused import guard for json if needed later
var _ = json.Valid
