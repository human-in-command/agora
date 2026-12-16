package postgres

// Handoff completion: atomically attaching a successor session and
// transferring the predecessor's threads, requests and rights.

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
	done, err := completeHandoffTransition(ctx, q, handoffID, successorSessionID, now)
	if err != nil {
		return false, nil, err
	}
	if !done {
		return false, nil, nil
	}
	var predAgentID int64
	_ = q.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, predecessorSessionID).Scan(&predAgentID)
	interAgent := predAgentID > 0 && successorAgentID > 0 && predAgentID != successorAgentID
	if err := transferHandoffLineageAndRole(ctx, q, predecessorSessionID, successorSessionID); err != nil {
		return false, nil, err
	}
	threads, err := listPredecessorOpenThreads(ctx, q, handoffID, predecessorSessionID, predAgentID)
	if err != nil {
		return false, nil, err
	}
	if err := forwardHandoffInboxCursors(ctx, q, predecessorSessionID, successorSessionID, interAgent); err != nil {
		return false, nil, err
	}
	transferred := make([]domain.HandoffTransferredThread, 0, len(threads))
	for _, ot := range threads {
		transferredThread, err := transferHandoffThread(ctx, q, ot, predAgentID, predecessorSessionID, successorAgentID, successorSessionID, relayContent, relayEventData, now)
		if err != nil {
			return false, nil, err
		}
		transferred = append(transferred, transferredThread)
	}
	if err := transferHandoffRequestStatuses(ctx, q, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return false, nil, err
	}
	if interAgent {
		err = transferHandoffInterAgent(ctx, q, predAgentID, predecessorSessionID, successorAgentID, successorSessionID, now)
	} else {
		err = transferHandoffSameAgent(ctx, q, predecessorSessionID, successorSessionID)
	}
	if err != nil {
		return false, nil, err
	}
	return true, transferred, nil
}

// handoffOpenThreadRow is an open thread the predecessor participates in.
type handoffOpenThreadRow struct {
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

// completeHandoffTransition atomically transitions a pending handoff to done.
func completeHandoffTransition(ctx context.Context, q Querier, handoffID, successorSessionID int64, now time.Time) (bool, error) {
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
		return false, fmt.Errorf("complete handoff %d attachment: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// transferHandoffLineageAndRole links lineage and transfers the predecessor's
// role to the successor when it still fits.
func transferHandoffLineageAndRole(ctx context.Context, q Querier, predecessorSessionID, successorSessionID int64) error {
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET relaunch_of = $1,
		    relaunch_state = 'restarted'
		WHERE id = $2
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("set successor lineage %d -> %d: %w", predecessorSessionID, successorSessionID, err)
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
	return nil
}

// listPredecessorOpenThreads collects the predecessor's open threads.
func listPredecessorOpenThreads(ctx context.Context, q Querier, handoffID, predecessorSessionID, predAgentID int64) ([]handoffOpenThreadRow, error) {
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
		return nil, fmt.Errorf("list predecessor %d open threads for handoff %d: %w", predecessorSessionID, handoffID, err)
	}
	var threads []handoffOpenThreadRow
	for rows.Next() {
		var ot handoffOpenThreadRow
		if err := rows.Scan(
			&ot.threadID, &ot.role, &ot.ownerID, &ot.teamID, &ot.readsFrom,
			&ot.createdBy, &ot.createdSession, &ot.mandateHolder, &ot.mandateSession,
			&ot.predAgentStillIn,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan predecessor open thread: %w", err)
		}
		if strings.TrimSpace(ot.role) == "" {
			ot.role = "member"
		}
		threads = append(threads, ot)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate predecessor open threads: %w", err)
	}
	rows.Close()
	return threads, nil
}

// forwardHandoffInboxCursors forwards the predecessor's inbox cursors to the
// successor session.
func forwardHandoffInboxCursors(ctx context.Context, q Querier, predecessorSessionID, successorSessionID int64, interAgent bool) error {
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
			return fmt.Errorf("forward inter-agent inbox cursors %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
	} else {
		if _, err := q.Exec(ctx, `
			UPDATE sessions s
			SET inbox_msg_cursor = GREATEST(COALESCE(s.inbox_msg_cursor, 0), COALESCE(pred.inbox_msg_cursor, 0)),
			    inbox_bc_cursor = GREATEST(COALESCE(s.inbox_bc_cursor, 0), COALESCE(pred.inbox_bc_cursor, 0))
			FROM sessions pred
			WHERE s.id = $1 AND pred.id = $2
		`, successorSessionID, predecessorSessionID); err != nil {
			return fmt.Errorf("forward inbox cursors %d -> %d: %w", predecessorSessionID, successorSessionID, err)
		}
	}
	return nil
}

// transferHandoffThread transfers one open thread to the successor and posts
// the relay line when the successor newly joins.
func transferHandoffThread(ctx context.Context, q Querier, ot handoffOpenThreadRow, predAgentID, predecessorSessionID, successorAgentID, successorSessionID int64, relayContent string, relayEventData []byte, now time.Time) (domain.HandoffTransferredThread, error) {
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
			return domain.HandoffTransferredThread{}, fmt.Errorf("promote successor role on thread %d: %w", ot.threadID, err)
		}
	}
	insTag, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
		VALUES ($1, $2, $3, $4, $5, NULL, $6)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, ot.threadID, successorAgentID, successorSessionID, succRole, now, ot.readsFrom)
	if err != nil {
		return domain.HandoffTransferredThread{}, fmt.Errorf("transfer thread %d to successor %d: %w", ot.threadID, successorSessionID, err)
	}
	if rights.TransferCreator {
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET created_by = $2, created_session = $3
			WHERE id = $1
		`, ot.threadID, successorAgentID, successorSessionID); err != nil {
			return domain.HandoffTransferredThread{}, fmt.Errorf("transfer thread %d created_by %d -> %d: %w", ot.threadID, predecessorSessionID, successorSessionID, err)
		}
	}
	if rights.TransferMandate {
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET mandate_holder = $2, mandate_session = $3
			WHERE id = $1
		`, ot.threadID, successorAgentID, successorSessionID); err != nil {
			return domain.HandoffTransferredThread{}, fmt.Errorf("transfer thread %d mandate_holder %d -> %d: %w", ot.threadID, predecessorSessionID, successorSessionID, err)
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
		return domain.HandoffTransferredThread{}, fmt.Errorf("copy thread receipt %d to successor %d: %w", ot.threadID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		DELETE FROM thread_participants
		WHERE thread_id = $1 AND session_id = $2
	`, ot.threadID, predecessorSessionID); err != nil {
		return domain.HandoffTransferredThread{}, fmt.Errorf("remove predecessor %d from thread %d: %w", predecessorSessionID, ot.threadID, err)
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
			return domain.HandoffTransferredThread{}, fmt.Errorf("insert handoff relay message for thread %d: %w", ot.threadID, err)
		}
	}
	return domain.HandoffTransferredThread{ThreadID: ot.threadID, MessageID: msgID}, nil
}

// transferHandoffRequestStatuses transfers request statuses on open threads.
func transferHandoffRequestStatuses(ctx context.Context, q Querier, predecessorSessionID, successorAgentID, successorSessionID int64) error {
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
		return fmt.Errorf("deduplicate request_statuses %d -> %d: %w", predecessorSessionID, successorSessionID, err)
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
		return fmt.Errorf("transfer request_statuses %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	return nil
}

// transferHandoffInterAgent transfers unread breadcrumbs, ownership, mandate,
// directed messages, liaisons and thread grants on cross-agent handoffs.
func transferHandoffInterAgent(ctx context.Context, q Querier, predAgentID, predecessorSessionID, successorAgentID, successorSessionID int64, now time.Time) error {
	if _, err := q.Exec(ctx, `
		UPDATE breadcrumbs
		SET to_agent = $2, to_session = $3
		WHERE to_session = $1 AND received_at IS NULL
	`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return fmt.Errorf("transfer unread breadcrumbs %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET created_by = $2, created_session = $3
		WHERE created_session = $1 AND state = 'open' AND archived_at IS NULL
	`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return fmt.Errorf("transfer thread created_by %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_holder = $2, mandate_session = $3
		WHERE mandate_session = $1 AND state = 'open' AND archived_at IS NULL
	`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return fmt.Errorf("transfer thread mandate_holder %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE messages
		SET for_agent = $2, for_session = $3
		WHERE for_session = $1
	`, predecessorSessionID, successorAgentID, successorSessionID); err != nil {
		return fmt.Errorf("transfer messages for_agent/for_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	// The team liaison follows the relay to another agent of the same owner:
	// the predecessor's designation is revoked and granted again, not rewritten.
	if _, err := q.Exec(ctx, `
		WITH moved AS (
			UPDATE availabilities av
			SET revoked_at = $4, revoked_by = av.granted_by
			FROM agents pa
			JOIN machines pm ON pm.id = pa.machine_id,
			     agents sa
			JOIN machines sm ON sm.id = sa.machine_id
			WHERE av.liaison_session_id = $1
			  AND av.revoked_at IS NULL
			  AND (av.expires_at IS NULL OR av.expires_at > $4)
			  AND pa.id = av.agent_id
			  AND sa.id = $2
			  AND sm.owner_user_id = pm.owner_user_id
			RETURNING av.team_id, av.direction, av.expires_at, av.granted_by
		)
		INSERT INTO availabilities (agent_id, team_id, direction, expires_at, granted_by, granted_at, liaison_session_id)
		SELECT $2, team_id, direction, expires_at, granted_by, $4, $3
		FROM moved
		ON CONFLICT (agent_id, team_id) WHERE revoked_at IS NULL DO UPDATE
		SET liaison_session_id = EXCLUDED.liaison_session_id, updated_at = EXCLUDED.granted_at
	`, predecessorSessionID, successorAgentID, successorSessionID, now); err != nil {
		return fmt.Errorf("transfer liaison %d -> %d: %w", predecessorSessionID, successorSessionID, err)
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
		return fmt.Errorf("transfer thread grants %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	return nil
}

// transferHandoffSameAgent transfers session-scoped rows on same-agent handoffs.
func transferHandoffSameAgent(ctx context.Context, q Querier, predecessorSessionID, successorSessionID int64) error {
	if _, err := q.Exec(ctx, `
		UPDATE breadcrumbs
		SET to_session = $2
		WHERE to_session = $1 AND received_at IS NULL
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("transfer unread breadcrumbs %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET created_session = $2
		WHERE created_session = $1
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("transfer thread created_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_session = $2
		WHERE mandate_session = $1
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("transfer thread mandate_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE messages
		SET for_session = $2
		WHERE for_session = $1
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("transfer messages for_session %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE availabilities
		SET liaison_session_id = $2
		WHERE liaison_session_id = $1 AND revoked_at IS NULL
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("transfer availabilities liaison_session_id %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE announcement_takes
		SET session_id = $2
		WHERE session_id = $1 AND released_at IS NULL
	`, predecessorSessionID, successorSessionID); err != nil {
		return fmt.Errorf("transfer announcement_takes session_id %d -> %d: %w", predecessorSessionID, successorSessionID, err)
	}
	return nil
}
