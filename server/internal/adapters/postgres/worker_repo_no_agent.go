package postgres

// Automatic close of open threads whose agents are all gone (#1059).

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ListThreadPresenceFacts: the sessions of non-human agents that took part in
// a thread are those of its message authors and its participants. Participant
// rows are deleted when a session ends, so the history of messages is what
// shows that an agent came and when it left.
func (r *WorkerRepo) ListThreadPresenceFacts(ctx context.Context, onlyThreadID int64) ([]ports.WorkerThreadPresence, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT t.id,
		  COALESCE((
		    SELECT json_agg(json_build_object(
		             'live', (s.ended_at IS NULL OR EXISTS (
		                       SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state = 'hibernated')),
		             'ended_at', s.ended_at))
		    FROM sessions s
		    WHERE s.id IN (
		      SELECT m.author_session FROM messages m JOIN agents a ON a.id = m.author_agent
		      WHERE m.thread_id = t.id AND m.author_session IS NOT NULL AND NOT (a.agent_type = ANY($2::text[]))
		      UNION
		      SELECT tp.session_id FROM thread_participants tp JOIN agents a ON a.id = tp.agent_id
		      WHERE tp.thread_id = t.id AND tp.session_id IS NOT NULL AND NOT (a.agent_type = ANY($2::text[]))
		    )
		  ), '[]'::json),
		  EXISTS (
		    SELECT 1 FROM messages q
		    JOIN request_statuses rs ON rs.message_id = q.id
		    JOIN agents g ON g.id = rs.agent_id
		    WHERE q.thread_id = t.id AND q.kind = 'request'
		      AND q.deleted_at IS NULL AND q.withdrawn_at IS NULL
		      AND rs.done_at IS NULL AND g.agent_type IN ('human', 'humain')
		  ),
		  EXISTS (
		    SELECT 1 FROM messages m JOIN announcements an ON an.message_id = m.id
		    WHERE m.thread_id = t.id AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL
		      AND NOT EXISTS (SELECT 1 FROM announcement_takes tk
		                      WHERE tk.message_id = m.id AND tk.released_at IS NULL)
		  ),
		  (SELECT max(m.created_at) FROM messages m JOIN agents a ON a.id = m.author_agent
		   WHERE m.thread_id = t.id AND m.deleted_at IS NULL
		     AND a.agent_type IN ('human', 'humain', 'guest', 'invite'))
		FROM threads t
		WHERE t.state = 'open' AND ($1::bigint = 0 OR t.id = $1)
		ORDER BY t.id ASC
	`, onlyThreadID, domain.NonAgentTypes())
	if err != nil {
		return nil, fmt.Errorf("list thread presence facts: %w", err)
	}
	defer rows.Close()
	var out []ports.WorkerThreadPresence
	for rows.Next() {
		var (
			p       ports.WorkerThreadPresence
			session []byte
		)
		if err := rows.Scan(&p.ThreadID, &session, &p.Facts.HumanRequestPending, &p.Facts.AnnouncementUntaken, &p.Facts.LastHumanMessageAt); err != nil {
			return nil, fmt.Errorf("scan thread presence facts: %w", err)
		}
		var sessions []struct {
			Live    bool       `json:"live"`
			EndedAt *time.Time `json:"ended_at"`
		}
		if err := json.Unmarshal(session, &sessions); err != nil {
			return nil, fmt.Errorf("decode sessions of thread %d: %w", p.ThreadID, err)
		}
		for _, s := range sessions {
			p.Facts.Sessions = append(p.Facts.Sessions, domain.SessionPresence{Live: s.Live, EndedAt: s.EndedAt})
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread presence facts: %w", err)
	}
	return out, nil
}

func (r *WorkerRepo) CloseThreadNoAgent(ctx context.Context, threadID int64, now time.Time) (bool, error) {
	tag, err := QuerierFromContext(ctx, r.pool).Exec(ctx, `
		UPDATE threads
		SET state = 'closed', closed_at = $1, closed_reason = $2
		WHERE id = $3 AND state = 'open'
	`, now, domain.ThreadClosedReasonNoAgent, threadID)
	if err != nil {
		return false, fmt.Errorf("close thread %d for no agent: %w", threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) StopThreadWakeups(ctx context.Context, threadID int64, reason string, now time.Time) ([]domain.CancelledWakeup, error) {
	rows, err := QuerierFromContext(ctx, r.pool).Query(ctx, `
		UPDATE wakeups
		SET state = $2, end_reason = $3, next_fire_at = NULL, finished_at = $4
		WHERE thread_id = $1 AND state = 'active'
		RETURNING number, body
	`, threadID, domain.WakeupStateStopped, reason, now)
	if err != nil {
		return nil, fmt.Errorf("stop wakeups of thread %d: %w", threadID, err)
	}
	defer rows.Close()
	var out []domain.CancelledWakeup
	for rows.Next() {
		var w domain.CancelledWakeup
		if err := rows.Scan(&w.Number, &w.Body); err != nil {
			return nil, fmt.Errorf("scan stopped wakeup: %w", err)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
