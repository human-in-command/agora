package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Session housekeeping repository: threadless sessions, silent launches,
// pending filings, thread freshness and stuck-session checks.

// --- 5. End-Without-Thread ---
// ListThreadlessSessions selects spawned sessions with no open thread, open or
// asleep: a sleeping session — ended, with a hibernated handoff — follows the
// same rule as an open one (#1020).
func (r *WorkerRepo) ListThreadlessSessions(ctx context.Context) ([]ports.WorkerThreadlessSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, a.id, a.name, m.id, m.name, s.code, COALESCE(s.role, ''),
		       s.adapter, a.agent_type, COALESCE(s.session_key, ''),
		       s.pid, COALESCE(s.cwd, ''), s.without_thread_warned_at,
		       GREATEST(
		           (SELECT MAX(msg.created_at)
		            FROM messages msg
		            WHERE msg.author_session = s.id
		              AND msg.deleted_at IS NULL
		              AND msg.kind <> 'system'),
		           (SELECT sm.measured_for
		            FROM session_metrics sm
		            WHERE sm.session_id = s.id),
		           s.started_at
		       ),
		       s.started_at,
		       (SELECT la.origin_thread_id FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1),
		       EXISTS (
		           SELECT 1 FROM actions ta
		           WHERE ta.target_session_id = s.id
		             AND ta.type IN ('agora/session.terminate', 'terminate')
		             AND ta.state IN ('requested', 'in_progress')
		       ),
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id
		             AND h.state IN ('handoff_note', 'launch')
		       ),
		       EXISTS (
		           SELECT 1 FROM availabilities av
		           WHERE av.liaison_session_id = s.id
		             AND av.revoked_at IS NULL
		       ),
		       (s.ended_at IS NOT NULL) AS sleeping
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE (
		        s.ended_at IS NULL
		        OR EXISTS (
		            SELECT 1 FROM handoffs hs
		            WHERE hs.session_id = s.id AND hs.state = 'hibernated'
		        )
		    )
		  AND a.agent_type <> 'human'
		  AND m.retired_at IS NULL
		  AND EXISTS (
		      SELECT 1 FROM actions la
		      WHERE la.target_session_id = s.id
		        AND la.type IN ('agora/host.session.spawn', 'launch')
		  )
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.session_id = s.id
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_participants tp
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE tp.session_id = s.id AND t.state = 'open'
		  )
		ORDER BY s.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list threadless sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerThreadlessSession
	for rows.Next() {
		var ts ports.WorkerThreadlessSession
		if err := rows.Scan(
			&ts.SessionID, &ts.AgentID, &ts.AgentName, &ts.MachineID, &ts.MachineName,
			&ts.Code, &ts.Role, &ts.Adapter, &ts.AgentType, &ts.SessionKey,
			&ts.PID, &ts.CWD, &ts.WithoutThreadWarnedAt, &ts.LastActivityAt,
			&ts.StartedAt, &ts.LaunchOriginThreadID,
			&ts.HasOpenTerminate, &ts.HasActiveHandoff, &ts.IsLiaison, &ts.Sleeping,
		); err != nil {
			return nil, fmt.Errorf("scan threadless session: %w", err)
		}
		out = append(out, ts)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) SetSessionWithoutThreadWarnedAt(ctx context.Context, sessionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET without_thread_warned_at = $2
		WHERE id = $1 AND without_thread_warned_at IS NULL
	`, sessionID, now)
	if err != nil {
		return false, fmt.Errorf("set without_thread_warned_at for session %d: %w", sessionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) ClearSessionWithoutThreadWarnedAt(ctx context.Context, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET without_thread_warned_at = NULL
		WHERE id = $1 AND without_thread_warned_at IS NOT NULL
	`, sessionID)
	if err != nil {
		return fmt.Errorf("clear without_thread_warned_at for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *WorkerRepo) ClearWithoutThreadWarnedForActiveThreadSessions(ctx context.Context) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE sessions s
		SET without_thread_warned_at = NULL
		WHERE (
		        s.ended_at IS NULL
		        OR EXISTS (
		            SELECT 1 FROM handoffs hs
		            WHERE hs.session_id = s.id AND hs.state = 'hibernated'
		        )
		    )
		  AND s.without_thread_warned_at IS NOT NULL
		  AND EXISTS (
		      SELECT 1
		      FROM thread_participants tp
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE tp.session_id = s.id AND t.state = 'open'
		  )
	`)
	if err != nil {
		return fmt.Errorf("clear without_thread_warned_at for active thread sessions: %w", err)
	}
	return nil
}

// --- 6. Silent Launches ---
func (r *WorkerRepo) ListSilentLaunches(ctx context.Context, olderThan, newerThan time.Time) ([]ports.WorkerSilentLaunch, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, a.origin_thread_id, COALESCE(m.name, '?'), a.parameters, a.finished_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines m ON m.id = i.machine_id
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.state = 'done'
		  AND a.target_session_id IS NULL
		  AND (a.result IS NULL OR (a.result->>'session_id') IS NULL)
		  AND a.finished_at IS NOT NULL
		  AND a.finished_at <= $1
		  AND a.finished_at >= $2
		  AND COALESCE((a.result->>'silent_reported')::boolean, FALSE) = FALSE
		  AND NOT EXISTS (
		      SELECT 1
		      FROM sessions s
		      JOIN agents ag ON ag.id = s.agent_id
		      WHERE NULLIF(COALESCE(a.result->>'session_key', ''), '') IS NOT NULL
		        AND s.session_key = a.result->>'session_key'
		        AND (
		            (i.machine_id IS NOT NULL AND ag.machine_id = i.machine_id)
		            OR (a.parameters ? 'machine_id' AND ag.machine_id = (a.parameters->>'machine_id')::bigint)
		        )
		  )
		ORDER BY a.id ASC
	`, olderThan, newerThan)
	if err != nil {
		return nil, fmt.Errorf("list silent launches: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerSilentLaunch
	for rows.Next() {
		var sl ports.WorkerSilentLaunch
		if err := rows.Scan(&sl.ActionID, &sl.OriginThreadID, &sl.MachineName, &sl.Parameters, &sl.FinishedAt); err != nil {
			return nil, fmt.Errorf("scan silent launch: %w", err)
		}
		out = append(out, sl)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) MarkSilentLaunchReported(ctx context.Context, actionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	patch, _ := json.Marshal(map[string]any{
		"silent_reported":    true,
		"silent_reported_at": now.UTC().Format(time.RFC3339),
	})
	tag, err := q.Exec(ctx, `
		UPDATE actions a
		SET result = COALESCE(a.result, '{}'::jsonb) || $1::jsonb
		WHERE a.id = $2
		  AND a.state = 'done'
		  AND a.target_session_id IS NULL
		  AND (a.result IS NULL OR (a.result->>'session_id') IS NULL)
		  AND COALESCE((a.result->>'silent_reported')::boolean, FALSE) = FALSE
		  AND NOT EXISTS (
		      SELECT 1
		      FROM sessions s
		      JOIN agents ag ON ag.id = s.agent_id
		      LEFT JOIN installations i ON i.id = a.target_installation_id
		      WHERE NULLIF(COALESCE(a.result->>'session_key', ''), '') IS NOT NULL
		        AND s.session_key = a.result->>'session_key'
		        AND (
		            (i.machine_id IS NOT NULL AND ag.machine_id = i.machine_id)
		            OR (a.parameters ? 'machine_id' AND ag.machine_id = (a.parameters->>'machine_id')::bigint)
		        )
		  )
	`, patch, actionID)
	if err != nil {
		return false, fmt.Errorf("mark silent launch %d reported: %w", actionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// --- 7. Deck Reading Filings ---
// DoneSessionChain follows completed handoffs from a session to its successors.
func (r *WorkerRepo) DoneSessionChain(ctx context.Context, sessionID int64) ([]domain.SessionChainLink, error) {
	return doneSessionChain(ctx, QuerierFromContext(ctx, r.pool), sessionID)
}

func (r *WorkerRepo) ListPendingFilings(ctx context.Context, olderThan time.Time) ([]ports.WorkerPendingFiling, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT dr.user_id, u.display_name, d.id, d.title, d.audience,
		       d.created_session, d.thread_id, t.subject, t.state,
		       dr.filed_at, COALESCE(dr.filed_comment, '')
		FROM deck_reads dr
		JOIN users u ON u.id = dr.user_id
		JOIN decks d ON d.id = dr.deck_id
		JOIN threads t ON t.id = d.thread_id
		WHERE dr.filed_at IS NOT NULL
		  AND dr.signalled_at IS NULL
		  AND dr.filed_at <= $1
		ORDER BY dr.user_id ASC, d.created_session ASC, d.thread_id ASC, dr.filed_at ASC
	`, olderThan)
	if err != nil {
		return nil, fmt.Errorf("list pending filings: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerPendingFiling
	for rows.Next() {
		var f ports.WorkerPendingFiling
		if err := rows.Scan(
			&f.UserID, &f.UserName, &f.DeckID, &f.DeckTitle, &f.DeckAudience,
			&f.CreatedSession, &f.ThreadID, &f.ThreadSubject, &f.ThreadState,
			&f.FiledAt, &f.FiledComment,
		); err != nil {
			return nil, fmt.Errorf("scan pending filing: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) MarkFilingsSignalled(ctx context.Context, userID int64, deckIDs []int64, now time.Time) error {
	if len(deckIDs) == 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE deck_reads
		SET signalled_at = $1
		WHERE user_id = $2
		  AND deck_id = ANY($3)
		  AND signalled_at IS NULL
	`, now, userID, deckIDs)
	if err != nil {
		return fmt.Errorf("mark filings signalled: %w", err)
	}
	return nil
}

// --- 8. Sweeper: Thread Freshness ---
func (r *WorkerRepo) ListThreadsDueForColdClose(ctx context.Context, cutoff time.Time) ([]ports.WorkerFreshnessThread, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT t.id, t.state, t.owner_user_id, t.team_id, t.last_activity_at, t.closed_at
		FROM threads t
		WHERE t.state = 'open'
		  AND t.last_activity_at <= $1
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages q
		      JOIN request_statuses rs ON rs.message_id = q.id
		      JOIN agents g ON g.id = rs.agent_id
		      WHERE q.thread_id = t.id
		        AND q.kind = 'request'
		        AND q.deleted_at IS NULL
		        AND q.withdrawn_at IS NULL
		        AND rs.done_at IS NULL
		        AND g.agent_type IN ('human', 'humain')
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages m
		      JOIN announcements an ON an.message_id = m.id
		      WHERE m.thread_id = t.id
		        AND m.deleted_at IS NULL
		        AND m.withdrawn_at IS NULL
		        AND NOT EXISTS (
		            SELECT 1
		            FROM announcement_takes tk
		            WHERE tk.message_id = m.id
		              AND tk.released_at IS NULL
		        )
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
		ORDER BY t.last_activity_at ASC, t.id ASC
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list threads due for cold close: %w", err)
	}
	defer rows.Close()
	return scanFreshnessThreads(rows)
}

func (r *WorkerRepo) ColdCloseThread(ctx context.Context, threadID int64, cutoff, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE threads t
		SET state = 'closed',
		    closed_at = $1,
		    closed_reason = 'cold'
		WHERE t.id = $2
		  AND t.state = 'open'
		  AND t.last_activity_at <= $3
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages q
		      JOIN request_statuses rs ON rs.message_id = q.id
		      JOIN agents g ON g.id = rs.agent_id
		      WHERE q.thread_id = t.id
		        AND q.kind = 'request'
		        AND q.deleted_at IS NULL
		        AND q.withdrawn_at IS NULL
		        AND rs.done_at IS NULL
		        AND g.agent_type IN ('human', 'humain')
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages m
		      JOIN announcements an ON an.message_id = m.id
		      WHERE m.thread_id = t.id
		        AND m.deleted_at IS NULL
		        AND m.withdrawn_at IS NULL
		        AND NOT EXISTS (
		            SELECT 1
		            FROM announcement_takes tk
		            WHERE tk.message_id = m.id
		              AND tk.released_at IS NULL
		        )
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
	`, now, threadID, cutoff)
	if err != nil {
		return false, fmt.Errorf("cold close thread %d: %w", threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) ListThreadsDueForArchive(ctx context.Context, cutoff time.Time) ([]ports.WorkerFreshnessThread, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT t.id, t.state, t.owner_user_id, t.team_id, t.last_activity_at, t.closed_at
		FROM threads t
		WHERE t.state = 'closed'
		  AND t.closed_at IS NOT NULL
		  AND t.closed_at <= $1
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
		ORDER BY t.closed_at ASC, t.id ASC
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list threads due for archive: %w", err)
	}
	defer rows.Close()
	return scanFreshnessThreads(rows)
}

func (r *WorkerRepo) ArchiveThread(ctx context.Context, threadID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE threads t
		SET state = 'archived',
		    archived_at = $1
		WHERE t.id = $2
		  AND t.state = 'closed'
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
	`, now, threadID)
	if err != nil {
		return false, fmt.Errorf("archive thread %d: %w", threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func scanFreshnessThreads(rows pgx.Rows) ([]ports.WorkerFreshnessThread, error) {
	var out []ports.WorkerFreshnessThread
	for rows.Next() {
		var t ports.WorkerFreshnessThread
		if err := rows.Scan(&t.ID, &t.State, &t.OwnerUserID, &t.TeamID, &t.LastActivityAt, &t.ClosedAt); err != nil {
			return nil, fmt.Errorf("scan freshness thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListOpenSessionsForStuckCheck returns all currently open non-human sessions
// for stuck-session detection.
func (r *WorkerRepo) ListOpenSessionsForStuckCheck(ctx context.Context) ([]ports.WorkerActiveSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id,
		       COALESCE(s.code, ''),
		       a.name,
		       a.agent_type,
		       m.name,
		       COALESCE(s.adapter, ''),
		       s.started_at,
		       (SELECT MAX(msg.created_at)
		        FROM messages msg
		        WHERE msg.author_session = s.id AND msg.deleted_at IS NULL)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		ORDER BY s.id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list open sessions for stuck check: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerActiveSession
	for rows.Next() {
		var row ports.WorkerActiveSession
		if err := rows.Scan(
			&row.SessionID,
			&row.Code,
			&row.AgentName,
			&row.AgentType,
			&row.MachineName,
			&row.Adapter,
			&row.StartedAt,
			&row.LastOwnMessageAt,
		); err != nil {
			return nil, fmt.Errorf("scan open session for stuck check: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate open sessions for stuck check: %w", err)
	}
	return out, nil
}

// CancelCompactionsOfEndedSessions cancels open manual compaction actions whose
// target session has ended, returning the cancelled action IDs.
func (r *WorkerRepo) CancelCompactionsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		UPDATE actions a
		SET state = 'cancelled',
		    finished_at = $1,
		    result = jsonb_build_object(
		        'observed', 'session_ended',
		        'by', 'sweeper',
		        'session_ended_at', to_char(s.ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		    )
		FROM sessions s
		WHERE a.target_session_id = s.id
		  AND s.ended_at IS NOT NULL
		  AND a.type IN ('agora/session.compact', 'compact', 'compacter')
		  AND a.state IN ('requested', 'in_progress')
		RETURNING a.id
	`, now)
	if err != nil {
		return nil, fmt.Errorf("cancel compactions of ended sessions: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan cancelled compaction id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
