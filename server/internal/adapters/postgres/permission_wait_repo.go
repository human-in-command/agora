package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.PermissionWaitRepository = (*OrchestrationRepo)(nil)

func (r *OrchestrationRepo) LockSessionRow(ctx context.Context, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	if err := q.QueryRow(ctx, `SELECT id FROM sessions WHERE id = $1 FOR UPDATE`, sessionID).Scan(&id); err != nil {
		return fmt.Errorf("lock session %d: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) ListOpenPermissionWaits(ctx context.Context, sessionID int64) ([]domain.OpenPermissionWait, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, COALESCE(parameters->>'depuis', ''),
		       COALESCE(parameters->>'description', '') <> ''
		FROM actions
		WHERE type = $1 AND target_session_id = $2 AND state = 'requested'
		ORDER BY id
	`, domain.ActionTypePermissionWait, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list open permission waits: %w", err)
	}
	defer rows.Close()
	var out []domain.OpenPermissionWait
	for rows.Next() {
		var o domain.OpenPermissionWait
		if err := rows.Scan(&o.ID, &o.Key, &o.HasDescription); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (r *OrchestrationRepo) PermissionWaitExistsForKey(ctx context.Context, sessionID int64, key string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM actions
			WHERE type = $1 AND target_session_id = $2 AND parameters->>'depuis' = $3
		)
	`, domain.ActionTypePermissionWait, sessionID, key).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check permission wait for key: %w", err)
	}
	return exists, nil
}

func permissionWaitParams(key string, perm *domain.PermissionBlock) map[string]any {
	p := map[string]any{"depuis": key}
	if perm != nil {
		if perm.Tool != "" {
			p["tool"] = perm.Tool
		}
		if perm.Description != "" {
			p["description"] = perm.Description
		}
	}
	return p
}

func (r *OrchestrationRepo) CreatePermissionWait(ctx context.Context, sessionID int64, key string, perm *domain.PermissionBlock, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	raw, err := json.Marshal(permissionWaitParams(key, perm))
	if err != nil {
		return 0, err
	}
	var id int64
	err = q.QueryRow(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
		VALUES ($1, $2, 'operator', 'agora', 1, 'requested', $3::jsonb, $4)
		RETURNING id
	`, domain.ActionTypePermissionWait, sessionID, raw, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("create permission wait: %w", err)
	}
	return id, nil
}

func (r *OrchestrationRepo) SetPermissionWaitDescription(ctx context.Context, id int64, perm *domain.PermissionBlock) error {
	if perm.IsEmpty() {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	raw, err := json.Marshal(map[string]any{"tool": perm.Tool, "description": perm.Description})
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		UPDATE actions SET parameters = COALESCE(parameters, '{}'::jsonb) || $2::jsonb
		WHERE id = $1 AND type = $3 AND state = 'requested'
	`, id, raw, domain.ActionTypePermissionWait)
	if err != nil {
		return fmt.Errorf("set permission wait description: %w", err)
	}
	return nil
}

func (r *OrchestrationRepo) ClosePermissionWait(ctx context.Context, id int64, state string, result map[string]any, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	raw, err := json.Marshal(result)
	if err != nil {
		return false, err
	}
	tag, err := q.Exec(ctx, `
		UPDATE actions
		SET state = $2, result = $3::jsonb, finished_at = $4,
		    parameters = COALESCE(parameters, '{}'::jsonb) - 'description'
		WHERE id = $1 AND type = $5 AND state = 'requested'
	`, id, state, raw, now, domain.ActionTypePermissionWait)
	if err != nil {
		return false, fmt.Errorf("close permission wait %d: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *OrchestrationRepo) ClosePermissionWaitsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error) {
	return closePermissionWaitsOfEndedSessions(ctx, QuerierFromContext(ctx, r.pool), now)
}

func closePermissionWaitsOfEndedSessions(ctx context.Context, q Querier, now time.Time) ([]int64, error) {
	rows, err := q.Query(ctx, `
		UPDATE actions a
		SET state = 'cancelled',
		    result = jsonb_build_object('constate', 'session_ended', 'par', 'sweeper', 'session_ended_at', s.ended_at),
		    finished_at = $2,
		    parameters = COALESCE(a.parameters, '{}'::jsonb) - 'description'
		FROM sessions s
		WHERE s.id = a.target_session_id AND s.ended_at IS NOT NULL
		  AND a.type = $1 AND a.state = 'requested'
		RETURNING a.id
	`, domain.ActionTypePermissionWait, now)
	if err != nil {
		return nil, fmt.Errorf("close permission waits of ended sessions: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *OrchestrationRepo) ListOpenPermissionWaitCards(ctx context.Context, ownerUserID int64) ([]ports.PermissionWaitCard, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT x.id, s.id, COALESCE(x.parameters->>'depuis', ''),
		       COALESCE(x.parameters->>'tool', ''), COALESCE(x.parameters->>'description', ''),
		       x.parameters ? 'vue', x.requested_at,
		       a.name || '@' || m.name, COALESCE(a.agent_type, ''), COALESCE(a.repo, ''), m.name,
		       s.code, COALESCE(s.role, '')
		FROM actions x
		JOIN sessions s ON s.id = x.target_session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE x.type = $1 AND x.state = 'requested' AND s.ended_at IS NULL
		  AND m.owner_user_id = $2
		ORDER BY COALESCE(x.parameters->>'depuis', ''), x.id
	`, domain.ActionTypePermissionWait, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list open permission wait cards: %w", err)
	}
	defer rows.Close()
	var out []ports.PermissionWaitCard
	for rows.Next() {
		var c ports.PermissionWaitCard
		if err := rows.Scan(&c.ID, &c.SessionID, &c.Key, &c.Tool, &c.Description, &c.Seen, &c.RequestedAt,
			&c.Handle, &c.AgentType, &c.Repo, &c.Machine, &c.SessionCode, &c.SessionRole); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

var _ ports.PermissionRequestLifecycleRepository = (*OrchestrationRepo)(nil)

const permissionRequestColumns = `pr.id, pr.request_id, pr.machine_id, pr.session_id, pr.kind, pr.tool, pr.input, pr.input_truncated,
	pr.input_sha256, pr.options, pr.state, pr.decision, pr.reason, pr.decided_by,
	pr.since, pr.expires_on, pr.decided_at, pr.created_at, pr.updated_at`

func (r *OrchestrationRepo) ListOpenPermissionRequestsForSession(ctx context.Context, sessionID int64) ([]domain.PermissionRequest, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `SELECT `+permissionRequestColumns+`
		FROM permission_requests pr
		WHERE pr.session_id = $1 AND pr.state = 'open'
		ORDER BY pr.id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list open permission requests for session %d: %w", sessionID, err)
	}
	defer rows.Close()
	var out []domain.PermissionRequest
	for rows.Next() {
		pr, err := scanPermissionRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

func (r *OrchestrationRepo) MarkPermissionRequestDelivered(ctx context.Context, requestID string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE permission_requests SET delivered_at = $2
		WHERE request_id = $1 AND delivered_at IS NULL AND state IN ('allowed', 'denied')
	`, requestID, now)
	if err != nil {
		return false, fmt.Errorf("mark permission request delivered: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// SweepPermissionRequests closes the open permission requests whose session
// has ended (cancelled) or whose deadline has passed (expired) and returns the
// closed request IDs with their final state.
func sweepPermissionRequests(ctx context.Context, q Querier, now time.Time) ([]ports.SweptPermissionRequest, error) {
	rows, err := q.Query(ctx, `
		UPDATE permission_requests pr
		SET state = CASE WHEN s.ended_at IS NOT NULL THEN 'cancelled' ELSE 'expired' END,
		    reason = CASE WHEN s.ended_at IS NOT NULL THEN 'session_ended' ELSE 'expired' END,
		    decided_at = COALESCE(pr.decided_at, $1),
		    updated_at = $1,
		    input = NULL
		FROM sessions s
		WHERE s.id = pr.session_id AND pr.state = 'open'
		  AND (s.ended_at IS NOT NULL OR pr.expires_on <= $1)
		RETURNING pr.id, pr.request_id, pr.machine_id, pr.session_id, pr.state
	`, now)
	if err != nil {
		return nil, fmt.Errorf("sweep permission requests: %w", err)
	}
	defer rows.Close()
	var out []ports.SweptPermissionRequest
	for rows.Next() {
		var sw ports.SweptPermissionRequest
		if err := rows.Scan(&sw.ID, &sw.RequestID, &sw.MachineID, &sw.SessionID, &sw.State); err != nil {
			return nil, err
		}
		out = append(out, sw)
	}
	return out, rows.Err()
}

var _ ports.WorkerPermissionSweeper = (*WorkerRepo)(nil)

func (r *WorkerRepo) ClosePermissionWaitsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error) {
	return closePermissionWaitsOfEndedSessions(ctx, QuerierFromContext(ctx, r.pool), now)
}

func (r *WorkerRepo) SweepPermissionRequests(ctx context.Context, now time.Time) ([]ports.SweptPermissionRequest, error) {
	return sweepPermissionRequests(ctx, QuerierFromContext(ctx, r.pool), now)
}
