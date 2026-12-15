package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/ports"
)

// ListSilentUnansweredCandidates returns, for each open session participating
// in an open thread, the incoming non-system messages posted after the
// session's last own activity in that thread (its last own message, its last
// own reaction, or its arrival in the thread). Only groups of at least two
// unanswered messages are returned, oldest first. Reachability is the
// session's own heartbeat (sessions.last_seen_at): the machines table carries
// no heartbeat of its own, and the agent heartbeat could be refreshed by a
// sibling session of the same agent.
func (r *WorkerRepo) ListSilentUnansweredCandidates(ctx context.Context, now time.Time, maxMachineAge time.Duration) ([]ports.SilentSessionCandidate, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.agent_id, COALESCE(s.code, ''), a.name, m.name,
		       COALESCE(s.adapter, ''), a.agent_type, s.last_seen_at,
		       (s.delivery_blocked IS NOT NULL) AS delivery_blocked,
		       tp.thread_id,
		       COUNT(DISTINCT msg.id) AS unanswered_count,
		       MIN(msg.created_at) AS oldest_unanswered_at
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN thread_participants tp ON tp.agent_id = a.id
		     AND (tp.session_id IS NULL OR tp.session_id = s.id)
		JOIN threads t ON t.id = tp.thread_id AND t.state = 'open'
		JOIN messages msg ON msg.thread_id = tp.thread_id
		     AND msg.kind IN ('message', 'request')
		     AND msg.deleted_at IS NULL
		     AND msg.id > tp.reads_from
		     AND msg.author_agent IS DISTINCT FROM a.id
		     AND msg.author_session IS DISTINCT FROM s.id
		     AND (msg.for_agent IS NULL OR msg.for_agent = a.id)
		     AND (msg.for_session IS NULL OR msg.for_session = s.id)
		     AND msg.created_at > GREATEST(
		         COALESCE((SELECT MAX(om.created_at)
		                   FROM messages om
		                   WHERE om.thread_id = tp.thread_id
		             AND om.author_session = s.id AND om.deleted_at IS NULL), s.started_at),
		         COALESCE((SELECT MAX(rx.created_at)
		                   FROM reactions rx
		                   WHERE rx.thread_id = tp.thread_id
		             AND rx.session_id = s.id), s.started_at),
		         tp.joined_at, s.started_at)
		WHERE s.ended_at IS NULL
		  AND a.agent_type <> 'human'
		  AND m.retired_at IS NULL
		  AND s.push_paused_at IS NULL
		  AND s.last_seen_at >= $1
		  AND s.delivery_blocked IS NULL
		GROUP BY s.id, a.id, m.name, tp.thread_id
		HAVING COUNT(DISTINCT msg.id) >= 2
		ORDER BY oldest_unanswered_at ASC, s.id ASC, tp.thread_id ASC
	`, now.Add(-maxMachineAge))
	if err != nil {
		return nil, fmt.Errorf("list silent unanswered candidates: %w", err)
	}
	defer rows.Close()

	var out []ports.SilentSessionCandidate
	for rows.Next() {
		var c ports.SilentSessionCandidate
		if err := rows.Scan(
			&c.SessionID, &c.AgentID, &c.Code, &c.AgentName, &c.MachineName,
			&c.Adapter, &c.AgentType, &c.MachineLastSeenAt, &c.DeliveryBlocked,
			&c.ThreadID, &c.UnansweredCount, &c.OldestUnansweredAt,
		); err != nil {
			return nil, fmt.Errorf("scan silent unanswered candidate: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate silent unanswered candidates: %w", err)
	}
	return out, nil
}

// PostSilentSessionAlertLine inserts the factual system line warning a thread
// that one of its sessions stays silent while its machine appears online. It
// returns the inserted message id, or 0 when the thread no longer shows the
// line (closed thread, filtered team line).
func (r *WorkerRepo) PostSilentSessionAlertLine(ctx context.Context, threadID, sessionID int64, body string, now time.Time) (int64, error) {
	msgID, shown, err := insertSystemMessage(ctx, QuerierFromContext(ctx, r.pool), threadID, body, "", nil, nil, &sessionID, now)
	if err != nil {
		return 0, fmt.Errorf("post silent session alert line in thread %d: %w", threadID, err)
	}
	if !shown {
		return 0, nil
	}
	return msgID, nil
}
