package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Handoff repository: orphan actions, live and abandoned handoffs, pending
// ends and successor inventory.

// --- 10. Sweeper: Orphan Actions ---
func (r *WorkerRepo) ListOpenActions(ctx context.Context) ([]ports.WorkerOrphanAction, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, a.type, a.state, a.target_session_id, a.target_installation_id,
		       a.origin_thread_id,
		       COALESCE(mi.name, ms.name, ''),
		       a.parameters, a.result, a.requested_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines mi ON mi.id = i.machine_id
		LEFT JOIN sessions s ON s.id = a.target_session_id
		LEFT JOIN agents ag ON ag.id = s.agent_id
		LEFT JOIN machines ms ON ms.id = ag.machine_id
		WHERE a.state IN ('requested', 'in_progress')
		  AND a.type <> 'permission_wait'
		ORDER BY a.requested_at ASC, a.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list open actions: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerOrphanAction
	for rows.Next() {
		var a ports.WorkerOrphanAction
		if err := rows.Scan(
			&a.ID, &a.Type, &a.State, &a.TargetSessionID, &a.TargetInstallationID,
			&a.OriginThreadID, &a.MachineName, &a.Parameters, &a.Result, &a.RequestedAt,
		); err != nil {
			return nil, fmt.Errorf("scan open action: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) FailOrphanAction(ctx context.Context, actionID int64, expectedState string, result []byte, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE actions
		SET state = 'failed',
		    result = $1,
		    finished_at = $2
		WHERE id = $3 AND state = $4
	`, result, now, actionID, expectedState)
	if err != nil {
		return false, fmt.Errorf("fail orphan action %d: %w", actionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) AbandonHandoffByLaunchAction(ctx context.Context, actionID int64, reason string, now time.Time) (int64, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		handoffID   int64
		sessionID   int64
		triggerKind string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    abandoned_at = $1,
		    due_at = NULL,
		    reason = $2
		WHERE action_id = $3 AND state = 'launch'
		RETURNING id, session_id, COALESCE(trigger_kind, 'manual')
	`, now, reason, actionID).Scan(&handoffID, &sessionID, &triggerKind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("abandon handoff by launch action %d: %w", actionID, err)
	}
	if triggerKind == "auto" {
		if err := r.maybeExcludeAfterRepeatedAbandons(ctx, sessionID, now); err != nil {
			return 0, false, err
		}
	}
	return handoffID, true, nil
}

func (r *WorkerRepo) MarkHandoffEndFailedByAction(ctx context.Context, actionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE handoffs
		SET end_mode = 'marked'
		WHERE end_action_id = $1 AND end_mode = 'terminated'
	`, actionID)
	if err != nil {
		return fmt.Errorf("mark handoff end failed for action %d: %w", actionID, err)
	}
	return nil
}

// --- 11. Sweeper: Handoffs Expiration & Gentle End ---
func (r *WorkerRepo) ListActiveHandoffs(ctx context.Context) ([]ports.WorkerActiveHandoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, h.state,
		       h.action_id, COALESCE(a.state, ''), a.result,
		       (s.ended_at IS NOT NULL) AS session_ended,
		       h.due_at, COALESCE(h.trigger_kind, 'manual')
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		LEFT JOIN actions a ON a.id = h.action_id
		WHERE h.state IN ('handoff_note', 'launch')
		ORDER BY h.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list active handoffs: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerActiveHandoff
	for rows.Next() {
		var h ports.WorkerActiveHandoff
		if err := rows.Scan(
			&h.ID, &h.SessionID, &h.AgentID, &h.State,
			&h.ActionID, &h.ActionState, &h.ActionResult,
			&h.SessionEnded, &h.DueAt, &h.TriggerKind,
		); err != nil {
			return nil, fmt.Errorf("scan active handoff: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) AbandonHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		sessionID   int64
		triggerKind string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    abandoned_at = $1,
		    due_at = NULL,
		    reason = $2
		WHERE id = $3 AND state IN ('handoff_note', 'launch')
		RETURNING session_id, COALESCE(trigger_kind, 'manual')
	`, now, reason, handoffID).Scan(&sessionID, &triggerKind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("abandon handoff %d: %w", handoffID, err)
	}
	if triggerKind == "auto" {
		if err := r.maybeExcludeAfterRepeatedAbandons(ctx, sessionID, now); err != nil {
			return false, err
		}
	}
	return true, nil
}

// SilentlyCancelHandoff transitions a pending handoff_note handoff on an
// already-ended session to abandoned with seen_at set, without running the
// automatic handoff circuit breaker or alerting the operator.
func (r *WorkerRepo) SilentlyCancelHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    abandoned_at = COALESCE(abandoned_at, $1),
		    seen_at = COALESCE(seen_at, $1),
		    due_at = NULL,
		    reason = COALESCE(NULLIF(reason, ''), $2)
		WHERE id = $3
		  AND state = 'handoff_note'
		  AND successor_session_id IS NULL
	`, now, reason, handoffID)
	if err != nil {
		return false, fmt.Errorf("silently cancel handoff %d: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) maybeExcludeAfterRepeatedAbandons(ctx context.Context, sessionID int64, now time.Time) error {
	return suspendAutoHandoffsAfterAbandon(ctx, QuerierFromContext(ctx, r.pool), sessionID, now)
}

// suspendAutoHandoffsAfterAbandon applies the automatic handoff circuit
// breaker once a handoff was abandoned: when the session's abandoned
// automatic relays reach the domain threshold, the session is excluded from
// further automatic handoffs, each of its open threads is told, and a visible
// incident carrying the re-enable action is persisted. The operator can lift
// the exclusion; the next abandonment suspends it again, and only then are
// the thread line and incident repeated.
func suspendAutoHandoffsAfterAbandon(ctx context.Context, q Querier, sessionID int64, now time.Time) error {
	var (
		abandoned   int
		agentID     int64
		ownerUserID int64
		agentName   string
		agentType   string
		adapter     string
		machineName string
		code        string
		role        *string
	)
	err := q.QueryRow(ctx, `
		SELECT (SELECT COUNT(*)::int
		        FROM handoffs ha
		        WHERE ha.session_id = s.id
		          AND ha.state = 'abandoned'
		          AND ha.trigger_kind = 'auto'),
		       s.agent_id, m.owner_user_id, ag.name, COALESCE(ag.agent_type, ''),
		       COALESCE(s.adapter, ''), m.name, COALESCE(s.code, ''), s.role
		FROM sessions s
		JOIN agents ag ON ag.id = s.agent_id
		JOIN machines m ON m.id = ag.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(&abandoned, &agentID, &ownerUserID, &agentName, &agentType, &adapter, &machineName, &code, &role)
	if err != nil {
		return fmt.Errorf("load session %d for the auto handoff breaker: %w", sessionID, err)
	}
	if !domain.AutoHandoffBreakerTripped(abandoned) {
		return nil
	}
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET auto_successor_excluded = TRUE
		WHERE id = $1
		  AND NOT COALESCE(auto_successor_excluded, FALSE)
	`, sessionID)
	if err != nil {
		return fmt.Errorf("exclude session %d after repeated handoff abandons: %w", sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}

	label := fmt.Sprintf("%s@%s#%s", agentName, machineName, code)
	if role != nil && *role != "" {
		label = fmt.Sprintf("%s (%s)", label, *role)
	}
	content := domain.HandoffLineAutoSuspended(label, abandoned)
	data, _ := json.Marshal(map[string]any{
		"session_id":     sessionID,
		"abandoned_auto": abandoned,
	})
	rows, err := q.Query(ctx, `
		SELECT t.id
		FROM threads t
		JOIN thread_participants tp ON tp.thread_id = t.id
		WHERE tp.session_id = $1
		  AND t.state = 'open'
	`, sessionID)
	if err != nil {
		return fmt.Errorf("list open threads of session %d for the auto handoff breaker: %w", sessionID, err)
	}
	// Drain the cursor before writing: one connection cannot pipeline a
	// reader and a writer.
	var threadIDs []int64
	for rows.Next() {
		var threadID int64
		if err := rows.Scan(&threadID); err != nil {
			rows.Close()
			return fmt.Errorf("scan open thread of session %d: %w", sessionID, err)
		}
		threadIDs = append(threadIDs, threadID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, threadID := range threadIDs {
		// The launch_failed event covers the outcome of the failed launches;
		// the event vocabulary is closed by a schema check.
		if _, _, err := insertSystemMessage(ctx, q, threadID, content, "launch_failed", data, &agentID, &sessionID, now); err != nil {
			return err
		}
	}

	var ownerPtr *int64
	if ownerUserID > 0 {
		uid := ownerUserID
		ownerPtr = &uid
	}
	inc := domain.BuildAutoHandoffBreakerIncident(
		sessionID,
		ownerPtr,
		machineName,
		agentName,
		code,
		domain.SessionTool(adapter, agentType),
		label,
		abandoned,
		now,
	)
	if _, err := q.Exec(ctx, `
		INSERT INTO connector_incidents (
			kind, severity, machine, owner_user_id, agent, session_code, tool,
			message, details, occurred_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11)
	`,
		inc.Kind,
		inc.Severity,
		inc.Machine,
		inc.OwnerUserID,
		inc.Agent,
		inc.SessionCode,
		inc.Tool,
		inc.Message,
		string(inc.Details),
		inc.OccurredAt,
		inc.CreatedAt,
	); err != nil {
		return fmt.Errorf("record auto handoff breaker incident for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *WorkerRepo) ListPendingHandoffEnds(ctx context.Context) ([]ports.WorkerPendingHandoffEnd, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, a.machine_id,
		       s.adapter, a.agent_type, COALESCE(s.session_key, ''),
		       s.code, s.pid, COALESCE(s.cwd, ''),
		       h.successor_session_id, (s.ended_at IS NOT NULL) AS session_ended,
		       h.wait_ends_at,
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
		                         li.machine_id = a.machine_id
		                         OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = a.machine_id)
		                     )
		                 )
		                 OR (
		                     la.target_session_id = s.id
		                     AND length(btrim(COALESCE(la.result->>'session_id', ''))) = 0
		                 )
		             )
		       ),
		       (SELECT la.origin_thread_id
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
		                      li.machine_id = a.machine_id
		                      OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = a.machine_id)
		                  )
		              )
		              OR (
		                  la.target_session_id = s.id
		                  AND length(btrim(COALESCE(la.result->>'session_id', ''))) = 0
		              )
		          )
		        ORDER BY CASE
		            WHEN btrim(COALESCE(la.result->>'session_id', '')) = s.id::text THEN 0
		            WHEN length(btrim(COALESCE(s.session_key, ''))) > 0 AND (
		                btrim(COALESCE(la.result->>'session_key', '')) = btrim(s.session_key)
		                OR btrim(COALESCE(la.parameters->>'session_key', '')) = btrim(s.session_key)
		            ) THEN 1
		            ELSE 2
		        END, la.id DESC
		        LIMIT 1)
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		JOIN agents a ON a.id = h.agent_id
		WHERE h.state = 'done'
		  AND h.end_mode IS NULL
		  AND h.wait_ends_at IS NOT NULL
		ORDER BY h.wait_ends_at ASC, h.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list pending handoff ends: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerPendingHandoffEnd
	for rows.Next() {
		var p ports.WorkerPendingHandoffEnd
		if err := rows.Scan(
			&p.ID, &p.SessionID, &p.AgentID, &p.MachineID,
			&p.Adapter, &p.AgentType, &p.SessionKey,
			&p.Code, &p.PID, &p.CWD,
			&p.SuccessorSessionID, &p.SessionEnded, &p.WaitEndsAt,
			&p.LaunchedByAgora, &p.OriginThreadID,
		); err != nil {
			return nil, fmt.Errorf("scan pending handoff end: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) CompletePendingHandoffEnd(ctx context.Context, handoffID int64, endMode string, endActionID *int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET end_mode = $1,
		    end_action_id = $2,
		    wait_ends_at = NULL
		WHERE id = $3 AND state = 'done' AND end_mode IS NULL AND wait_ends_at IS NOT NULL
	`, endMode, endActionID, handoffID)
	if err != nil {
		return false, fmt.Errorf("complete pending handoff end %d: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// BuildSessionThreadInventory delegates to OrchestrationRepo for emergency
// credit-rescue handoff instruction generation.
func (r *WorkerRepo) BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error) {
	return (&OrchestrationRepo{pool: r.pool}).BuildSessionThreadInventory(ctx, sessionID, agentID, now)
}

// ListAliveSpawnedSessions delegates to OrchestrationRepo for emergency
// credit-rescue handoff instruction generation.
func (r *WorkerRepo) ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error) {
	return (&OrchestrationRepo{pool: r.pool}).ListAliveSpawnedSessions(ctx, sessionID)
}

// ListRecentThreadMessages delegates to OrchestrationRepo for emergency
// credit-rescue handoff instruction generation.
func (r *WorkerRepo) ListRecentThreadMessages(ctx context.Context, sessionID int64, threadIDs []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error) {
	return (&OrchestrationRepo{pool: r.pool}).ListRecentThreadMessages(ctx, sessionID, threadIDs, perThread)
}
