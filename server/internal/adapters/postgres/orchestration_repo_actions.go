package postgres

// OrchestrationRepo actions: creation, reads, machine claiming, completion and
// spawn action lookup.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (r *OrchestrationRepo) CreateAction(ctx context.Context, a domain.Action) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	depth := a.Depth
	if depth < 1 {
		depth = 1
	}
	state := a.State
	if state == "" {
		state = domain.ActionStateRequested
	}
	var out domain.Action
	err := q.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, target_installation_id, target_tool_account_id,
			requester_kind, requester_agent_id, requester_session_id, requester_handle,
			origin_thread_id, parent_action_id, depth, state, parameters, result,
			requested_at, finished_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		RETURNING id, type, target_session_id, target_installation_id, target_tool_account_id,
		          requester_kind, requester_agent_id, requester_session_id, requester_handle,
		          origin_thread_id, parent_action_id, depth, state, parameters, result,
		          requested_at, finished_at
	`, a.Type, a.TargetSessionID, a.TargetInstallationID, a.TargetToolAccountID,
		a.RequesterKind, a.RequesterAgentID, a.RequesterSessionID, a.RequesterHandle,
		a.OriginThreadID, a.ParentActionID, depth, state, nullableJSON(a.Parameters), nullableJSON(a.Result),
		a.RequestedAt, a.FinishedAt).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		return domain.Action{}, fmt.Errorf("create action %q: %w", a.Type, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetActionByID(ctx context.Context, id int64) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		SELECT id, type, target_session_id, target_installation_id, target_tool_account_id,
		       requester_kind, requester_agent_id, requester_session_id, requester_handle,
		       origin_thread_id, parent_action_id, depth, state, parameters, result,
		       requested_at, finished_at
		FROM actions
		WHERE id = $1
	`, id).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrNotFound
		}
		return domain.Action{}, fmt.Errorf("get action %d: %w", id, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetActionOwnership(ctx context.Context, actionID int64) (int64, int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var machineID, ownerUserID int64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(mi.id, ms.id, mp.id, 0),
		       COALESCE(mi.owner_user_id, ms.owner_user_id, mp.owner_user_id, ta.owner_user_id, 0)
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines mi ON mi.id = i.machine_id
		LEFT JOIN sessions s ON s.id = a.target_session_id
		LEFT JOIN agents ag ON ag.id = s.agent_id
		LEFT JOIN machines ms ON ms.id = ag.machine_id
		LEFT JOIN machines mp ON (a.parameters ? 'machine_id' AND mp.id = (a.parameters->>'machine_id')::bigint)
		LEFT JOIN tool_accounts ta ON ta.id = a.target_tool_account_id
		WHERE a.id = $1
	`, actionID).Scan(&machineID, &ownerUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, domain.ErrNotFound
		}
		return 0, 0, fmt.Errorf("get action %d ownership: %w", actionID, err)
	}
	return machineID, ownerUserID, nil
}

func (r *OrchestrationRepo) ClaimPendingActionsForMachine(ctx context.Context, machineID int64, limit int) ([]domain.Action, error) {
	if limit <= 0 {
		limit = 20
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH candidate AS (
			SELECT a.id
			FROM actions a
			LEFT JOIN installations i ON i.id = a.target_installation_id
			LEFT JOIN sessions s ON s.id = a.target_session_id
			LEFT JOIN agents ag ON ag.id = s.agent_id
			WHERE a.state = 'requested'
			  -- Only claim connector-executable action types; human-lane actions
			  -- such as permission_wait and agora/session.compact must never be
			  -- claimed by a machine connector poll.
			  AND a.type IN (
			      'agora/host.session.spawn', 'launch', 'spawn',
			      'agora/session.terminate', 'terminate',
			      'agora/session.effort.set', 'effort',
			      'agora/host.fs.browse', 'browse'
			  )
			  AND (
			      i.machine_id = $1
			      OR ag.machine_id = $1
			      OR (a.parameters ? 'machine_id' AND (a.parameters->>'machine_id')::bigint = $1)
			  )
			ORDER BY a.requested_at ASC, a.id ASC
			LIMIT $2
			FOR UPDATE OF a SKIP LOCKED
		)
		UPDATE actions a
		SET state = 'in_progress'
		FROM candidate c
		WHERE a.id = c.id
		RETURNING a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		          a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		          a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		          a.requested_at, a.finished_at
	`, machineID, limit)
	if err != nil {
		return nil, fmt.Errorf("claim pending actions for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	out := make([]domain.Action, 0)
	for rows.Next() {
		var a domain.Action
		if err := rows.Scan(
			&a.ID, &a.Type, &a.TargetSessionID, &a.TargetInstallationID, &a.TargetToolAccountID,
			&a.RequesterKind, &a.RequesterAgentID, &a.RequesterSessionID, &a.RequesterHandle,
			&a.OriginThreadID, &a.ParentActionID, &a.Depth, &a.State, &a.Parameters, &a.Result,
			&a.RequestedAt, &a.FinishedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claimed action: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed actions: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) CompleteAction(ctx context.Context, actionID int64, state string, result []byte, finishedAt time.Time) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		UPDATE actions
		SET state = $2,
		    result = CASE
		        WHEN actions.result ? 'session_id' AND NOT (COALESCE($3::jsonb, '{}'::jsonb) ? 'session_id')
		        THEN COALESCE($3::jsonb, '{}'::jsonb) || jsonb_build_object('session_id', actions.result->'session_id')
		        ELSE $3::jsonb
		    END,
		    finished_at = $4
		WHERE id = $1
		  AND state IN ('requested', 'in_progress')
		RETURNING id, type, target_session_id, target_installation_id, target_tool_account_id,
		          requester_kind, requester_agent_id, requester_session_id, requester_handle,
		          origin_thread_id, parent_action_id, depth, state, parameters, result,
		          requested_at, finished_at
	`, actionID, state, nullableJSON(result), finishedAt).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrConflict
		}
		return domain.Action{}, fmt.Errorf("complete action %d: %w", actionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) FindUnattachedSpawnActionBySessionKey(ctx context.Context, machineID int64, sessionKey string) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		SELECT a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		       a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		       a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		       a.requested_at, a.finished_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.state IN ('in_progress', 'done')
		  AND a.target_session_id IS NULL
		  AND (a.result IS NULL OR (a.result->>'session_id') IS NULL)
		  AND a.result->>'session_key' = $2
		  AND (
		      i.machine_id = $1
		      OR (a.parameters ? 'machine_id' AND (a.parameters->>'machine_id')::bigint = $1)
		  )
		ORDER BY a.id DESC
		LIMIT 1
	`, machineID, sessionKey).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrNotFound
		}
		return domain.Action{}, fmt.Errorf("find unattached spawn action for key %q on machine %d: %w", sessionKey, machineID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) FindSpawnActionForSession(ctx context.Context, sessionID, machineID int64, sessionKey string) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		SELECT a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		       a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		       a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		       a.requested_at, a.finished_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND NOT (
		      a.result IS NOT NULL
		      AND length(btrim(COALESCE(a.result->>'session_id', ''))) > 0
		      AND btrim(a.result->>'session_id') <> ($1::bigint)::text
		  )
		  AND (
		      btrim(COALESCE(a.result->>'session_id', '')) = ($1::bigint)::text
		      OR (
		          length(btrim($3::text)) > 0
		          AND (
		              btrim(COALESCE(a.result->>'session_key', '')) = btrim($3::text)
		              OR btrim(COALESCE(a.parameters->>'session_key', '')) = btrim($3::text)
		          )
		          AND (
		              i.machine_id = $2::bigint
		              OR (a.parameters ? 'machine_id' AND (a.parameters->>'machine_id') ~ '^[0-9]+$' AND (a.parameters->>'machine_id')::bigint = $2::bigint)
		          )
		      )
		      OR (
		          a.target_session_id = $1::bigint
		          AND length(btrim(COALESCE(a.result->>'session_id', ''))) = 0
		      )
		  )
		ORDER BY CASE
		    WHEN btrim(COALESCE(a.result->>'session_id', '')) = ($1::bigint)::text THEN 0
		    WHEN length(btrim($3::text)) > 0 AND (
		        btrim(COALESCE(a.result->>'session_key', '')) = btrim($3::text)
		        OR btrim(COALESCE(a.parameters->>'session_key', '')) = btrim($3::text)
		    ) THEN 1
		    ELSE 2
		END, a.id DESC
		LIMIT 1
	`, sessionID, machineID, strings.TrimSpace(sessionKey)).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrNotFound
		}
		return domain.Action{}, fmt.Errorf("find spawn action for session %d: %w", sessionID, err)
	}
	return out, nil
}

// FindAliveChainLaunch implements ports.OrchestrationRepo: the newest Odea-chosen
// launch (#1007 C) of this requester, thread and role that is still alive per the
// domain's ChainAlive: a launch requested less than ChainAliveMaxAge ago, or a
// finished one whose session is open, has not finished its first turn
// (firstTurnOverSQL, shared with ListOpenCreditSessions) and started less than
// ChainAliveMaxAge ago.
func (r *OrchestrationRepo) FindAliveChainLaunch(ctx context.Context, requesterKind string, requesterAgentID, requesterSessionID *int64, threadID int64, role string, now time.Time) (domain.Action, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	// The chain-alive rule is the domain's (FirstTurnOver + ChainAliveMaxAge); the
	// first-turn-over fragment is shared with ListOpenCreditSessions, and $6 is the
	// cutoff, now minus ChainAliveMaxAge.
	cutoff := now.Add(-domain.ChainAliveMaxAge).UTC()
	err := q.QueryRow(ctx, `
		SELECT a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		       a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		       a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		       a.requested_at, a.finished_at
		FROM actions a
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.parameters->>'choice' = 'odea'
		  AND a.requester_kind = $1
		  AND COALESCE(a.requester_agent_id, 0) = COALESCE($2, 0)
		  AND COALESCE(a.requester_session_id, 0) = COALESCE($3, 0)
		  AND a.parameters ? 'thread_id'
		  AND (a.parameters->>'thread_id') ~ '^[0-9]+$'
		  AND (a.parameters->>'thread_id')::bigint = $4
		  AND COALESCE(a.parameters->>'role', '') = $5
		  AND (
		      (a.state IN ('requested', 'in_progress') AND a.requested_at > $6)
		      OR (
		          a.state = 'done'
		          AND a.result IS NOT NULL
		          AND (a.result->>'session_id') ~ '^[0-9]+$'
		          AND EXISTS (
		              SELECT 1 FROM sessions s
		              WHERE s.id = (a.result->>'session_id')::bigint
		                AND s.ended_at IS NULL
		                AND NOT `+
		firstTurnOverSQL+
		`
		                AND s.started_at > $6
		          )
		      )
		  )
		ORDER BY a.id DESC
		LIMIT 1
	`, requesterKind, requesterAgentID, requesterSessionID, threadID, role, cutoff).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, false, nil
		}
		return domain.Action{}, false, fmt.Errorf("find alive chain launch: %w", err)
	}
	return out, true, nil
}
