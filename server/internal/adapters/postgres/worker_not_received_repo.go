package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/ports"
)

// ListMessageNotReceivedCandidates returns, for each open and online session
// participating in an open thread, the first message its thread receipts
// have not reached (thread_receipts.received_upto behind it). The lag is
// read from receipts only: a session that received the messages but stayed
// silent is normal and never appears here (#1039). Reachability is the
// session's own heartbeat (sessions.last_seen_at). Sessions that have written
// or reacted in the thread after the lagging message are excluded, so a live
// session reading messages without advancing its receipt is not falsely alerted.
// Sessions whose delivery is held (HeldAt, Suspended, or CreditPaused) are also
// excluded, per the same rule used by FetchUndeliveredItems. The lag never
// starts before the session itself: a successor launched by a handoff is not
// late on a message written before it existed.
func (r *WorkerRepo) ListMessageNotReceivedCandidates(ctx context.Context, now time.Time, maxOnlineAge time.Duration) ([]ports.MessageNotReceivedCandidate, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.agent_id, COALESCE(s.code, ''), a.name, m.name,
		       COALESCE(s.adapter, ''), a.agent_type, s.last_seen_at,
		       tp.thread_id,
		       MIN(msg.id) AS lagging_message_id,
		       GREATEST(MIN(msg.created_at), s.started_at) AS lagging_since,
		       COALESCE(MAX(r.received_upto), 0) AS received_upto,
		       MAX(s.inbox_msg_cursor) AS inbox_msg_cursor
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN thread_participants tp ON tp.agent_id = a.id
		     AND (tp.session_id IS NULL OR tp.session_id = s.id)
		JOIN threads t ON t.id = tp.thread_id AND t.state = 'open'
		LEFT JOIN thread_receipts r ON r.session_id = s.id AND r.thread_id = tp.thread_id
		JOIN messages msg ON msg.thread_id = tp.thread_id
		     AND msg.id > COALESCE(r.received_upto, 0)
		     AND msg.id > tp.reads_from
		     AND msg.kind <> 'system'
		     AND msg.deleted_at IS NULL
		     AND msg.archived_at IS NULL
		     AND msg.author_session IS DISTINCT FROM s.id
		WHERE s.ended_at IS NULL
		  AND a.agent_type <> 'human'
		  AND m.retired_at IS NULL
		  AND s.push_paused_at IS NULL
		  AND s.delivery_blocked IS NULL
		  AND s.last_seen_at >= $1
		  AND NOT EXISTS (
		      SELECT 1 FROM messages wm
		      WHERE wm.thread_id = tp.thread_id
		        AND wm.author_session = s.id
		        AND wm.id > COALESCE(r.received_upto, 0))
		  AND NOT EXISTS (
		      SELECT 1 FROM reactions wr
		      WHERE wr.thread_id = tp.thread_id
		        AND wr.session_id = s.id
		        AND wr.message_id > COALESCE(r.received_upto, 0))
		GROUP BY s.id, a.id, m.name, tp.thread_id, s.inbox_msg_cursor
		ORDER BY lagging_since ASC, s.id ASC, tp.thread_id ASC
	`, now.Add(-maxOnlineAge))
	if err != nil {
		return nil, fmt.Errorf("list message not received candidates: %w", err)
	}
	defer rows.Close()

	var out []ports.MessageNotReceivedCandidate
	sessionIDs := make([]int64, 0)
	for rows.Next() {
		var c ports.MessageNotReceivedCandidate
		if err := rows.Scan(
			&c.SessionID, &c.AgentID, &c.Code, &c.AgentName, &c.MachineName,
			&c.Adapter, &c.AgentType, &c.LastSeenAt,
			&c.ThreadID, &c.LaggingMessageID, &c.LaggingSince, &c.ReceivedUpto,
			&c.InboxMsgCursor,
		); err != nil {
			return nil, fmt.Errorf("scan message not received candidate: %w", err)
		}
		out = append(out, c)
		sessionIDs = append(sessionIDs, c.SessionID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate message not received candidates: %w", err)
	}

	// Load delivery states for all candidates to exclude held sessions (same rule
	// as FetchUndeliveredItems: HeldAt, Suspended, or CreditPaused).
	if len(sessionIDs) > 0 {
		orch := NewOrchestrationRepo(r.pool)
		deliveryStates, err := orch.GetDeliverySessionStates(ctx, sessionIDs)
		if err != nil {
			return nil, fmt.Errorf("load delivery states: %w", err)
		}
		filtered := make([]ports.MessageNotReceivedCandidate, 0, len(out))
		for _, c := range out {
			st, ok := deliveryStates[c.SessionID]
			if ok && st.DeliveryHeld() {
				continue // skip sessions whose delivery is held
			}
			filtered = append(filtered, c)
		}
		out = filtered
	}

	return out, nil
}

// PostMessageNotReceivedAlertLine inserts the factual system line warning a thread
// that one of its sessions has not received a message while appearing online.
// It returns the inserted message id, or 0 when the thread no longer shows the
// line (closed thread, filtered team line).
func (r *WorkerRepo) PostMessageNotReceivedAlertLine(ctx context.Context, threadID, sessionID int64, body string, now time.Time) (int64, error) {
	msgID, shown, err := insertSystemMessage(ctx, QuerierFromContext(ctx, r.pool), threadID, body, "", nil, nil, &sessionID, now)
	if err != nil {
		return 0, fmt.Errorf("post message not received alert line in thread %d: %w", threadID, err)
	}
	if !shown {
		return 0, nil
	}
	return msgID, nil
}
