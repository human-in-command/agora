package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Session expiry repository: idle-session expiration and thread removal.

// --- 9. Sweeper: Idle Sessions ---
func (r *WorkerRepo) ExpireIdleSessions(
	ctx context.Context,
	defaultCutoff time.Time,
	byAdapter map[string]time.Time,
	now time.Time,
) ([]ports.WorkerExpiredSession, error) {
	q := QuerierFromContext(ctx, r.pool)

	// Load candidate open sessions whose last_seen_at is older than the most
	// recent possible cutoff (default or any per-adapter override), then apply
	// exact per-adapter cutoff comparison in Go before updating.
	maxCutoff := defaultCutoff
	for _, c := range byAdapter {
		if c.After(maxCutoff) {
			maxCutoff = c
		}
	}

	rows, err := q.Query(ctx, `
		SELECT s.id, a.id, a.name, m.name, s.code, COALESCE(s.role, ''), s.adapter, s.last_seen_at
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND s.last_seen_at <= $1
		ORDER BY s.id ASC
	`, maxCutoff)
	if err != nil {
		return nil, fmt.Errorf("query idle sessions: %w", err)
	}

	type candidate struct {
		sess       ports.WorkerExpiredSession
		adapter    string
		lastSeenAt time.Time
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(
			&c.sess.SessionID, &c.sess.AgentID, &c.sess.AgentName,
			&c.sess.MachineName, &c.sess.Code, &c.sess.Role,
			&c.adapter, &c.lastSeenAt,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan idle session: %w", err)
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var expired []ports.WorkerExpiredSession
	for _, c := range cands {
		cutoff := defaultCutoff
		if custom, ok := byAdapter[c.adapter]; ok {
			cutoff = custom
		}
		if c.lastSeenAt.After(cutoff) {
			continue
		}
		tag, err := q.Exec(ctx, `
			UPDATE sessions
			SET ended_at = $1, end_reason = 'expired'
			WHERE id = $2 AND ended_at IS NULL
		`, now, c.sess.SessionID)
		if err != nil {
			return nil, fmt.Errorf("expire session %d: %w", c.sess.SessionID, err)
		}
		if tag.RowsAffected() > 0 {
			expired = append(expired, c.sess)
		}
	}
	return expired, nil
}

func (r *WorkerRepo) RemoveExpiredSessionFromThreads(ctx context.Context, sess ports.WorkerExpiredSession, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var hibernated bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM handoffs
			WHERE session_id = $1 AND state = 'hibernated'
		)
	`, sess.SessionID).Scan(&hibernated); err != nil {
		return nil, fmt.Errorf("check hibernated handoff for expired session %d: %w", sess.SessionID, err)
	}
	if hibernated {
		// Keep open threads, creator role, and mandates intact while the
		// session sleeps in a hibernated handoff awaiting wake-up.
		return nil, nil
	}
	rows, err := q.Query(ctx, `
		DELETE FROM thread_participants
		WHERE session_id = $1
		RETURNING thread_id
	`, sess.SessionID)
	if err != nil {
		return nil, fmt.Errorf("remove expired session %d from threads: %w", sess.SessionID, err)
	}
	var tids []int64
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan removed thread id: %w", err)
		}
		tids = append(tids, tid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Lift any fixed mandate held by this expired session.
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_mode = 'floating',
		    mandate_holder = NULL,
		    mandate_since = NULL,
		    mandate_session = NULL
		WHERE mandate_session = $1
	`, sess.SessionID); err != nil {
		return nil, fmt.Errorf("lift mandate for expired session %d: %w", sess.SessionID, err)
	}

	// Post a system line in each open thread the session left.
	label := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	if sess.Role != "" {
		label = fmt.Sprintf("%s (%s)", label, sess.Role)
	}
	data, _ := json.Marshal(map[string]any{
		"who":    label,
		"reason": "session_expired",
	})
	content := fmt.Sprintf("%s left the thread (session expired after inactivity).", label)
	var openTids []int64
	for _, tid := range tids {
		var state string
		if err := q.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, tid).Scan(&state); err != nil {
			continue
		}
		if state != domain.ThreadStateOpen {
			continue
		}
		if _, ok, err := r.InsertSystemMessage(ctx, tid, content, "left", data, &sess.AgentID, &sess.SessionID, now); err != nil {
			return nil, err
		} else if ok {
			openTids = append(openTids, tid)
		}
	}
	return openTids, nil
}
