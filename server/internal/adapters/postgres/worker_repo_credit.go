package postgres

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

// Credit anti-cascade repository: tool accounts, quotas, arbitration inputs,
// held messages, rescue handoffs and worker actions.

// --- 4. Credit Failover ---
func (r *WorkerRepo) ListToolAccountOwners(ctx context.Context) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `SELECT DISTINCT owner_user_id FROM tool_accounts ORDER BY owner_user_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list tool account owners: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, fmt.Errorf("scan owner id: %w", err)
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) GetOwnerAutoSwitchOnUnavailable(ctx context.Context, ownerUserID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var enabled bool
	err := q.QueryRow(ctx, `SELECT auto_switch_on_unavailable FROM users WHERE id = $1`, ownerUserID).Scan(&enabled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("get auto_switch_on_unavailable for user %d: %w", ownerUserID, err)
	}
	return enabled, nil
}

func (r *WorkerRepo) GetOwnerWakeupsPaused(ctx context.Context, ownerUserID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var paused bool
	err := q.QueryRow(ctx, `SELECT wakeups_paused FROM users WHERE id = $1`, ownerUserID).Scan(&paused)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DefaultWakeupsPaused, nil
		}
		return false, fmt.Errorf("get wakeups_paused for user %d: %w", ownerUserID, err)
	}
	return paused, nil
}

func (r *WorkerRepo) ListOwnerToolAccounts(ctx context.Context, ownerUserID int64) ([]domain.ToolAccount, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT ta.id, ta.owner_user_id, ta.provider, ta.label, ta.type,
		       ta.billing_tier, COALESCE(ta.billing_tier_override, ''), ta.billing_tier_override_at,
		       COALESCE(ta.preferred_tool, ''),
		       ta.capabilities, ta.key, ta.created_at,
		       COALESCE(tac.state = 'confirmed', FALSE) AS manual_only,
		       COALESCE(tas.state = 'confirmed', FALSE) AS suspended,
		       CASE WHEN tas.state = 'confirmed' AND tas.switches_sessions THEN tas.decided_at END,
		       CASE tazdr.state WHEN 'confirmed' THEN 'yes' WHEN 'excluded' THEN 'no' ELSE '' END,
		       COALESCE(tasup.state = 'confirmed', FALSE) AS supervised,
		       COALESCE(taap.state, '') AS auto_pick_state,
		       COALESCE(lw.weight, 'normal')
		FROM tool_accounts ta
		LEFT JOIN launch_weights lw
		       ON lw.owner_user_id = ta.owner_user_id AND lw.provider = lower(ta.provider)
		LEFT JOIN tool_account_choices tac
		       ON tac.tool_account_id = ta.id AND tac.kind = 'manual_only'
		LEFT JOIN tool_account_choices tas
		       ON tas.tool_account_id = ta.id AND tas.kind = 'suspended'
		LEFT JOIN tool_account_choices tazdr
		       ON tazdr.tool_account_id = ta.id AND tazdr.kind = 'zdr'
		LEFT JOIN tool_account_choices tasup
		       ON tasup.tool_account_id = ta.id AND tasup.kind = 'supervised'
		LEFT JOIN tool_account_choices taap
		       ON taap.tool_account_id = ta.id AND taap.kind = 'auto_pick'
		WHERE ta.owner_user_id = $1
		ORDER BY ta.id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owner tool accounts: %w", err)
	}
	defer rows.Close()
	var out []domain.ToolAccount
	for rows.Next() {
		var (
			a                   domain.ToolAccount
			billingTier         string
			billingTierOverride string
			autoPickState       string
		)
		if err := rows.Scan(
			&a.ID, &a.OwnerUserID, &a.Provider, &a.Label, &a.Type,
			&billingTier, &billingTierOverride, &a.BillingTierOverrideAt, &a.PreferredTool,
			&a.Capabilities, &a.Key, &a.CreatedAt, &a.ManualOnly, &a.Suspended,
			&a.SwitchesSessionsSince, &a.ZDR, &a.Supervised, &autoPickState, &a.Weight,
		); err != nil {
			return nil, fmt.Errorf("scan tool account: %w", err)
		}
		a.BillingTier = domain.NormalizeBillingTier(domain.BillingTier(billingTier), a.Type)
		a.BillingTierOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(billingTierOverride)))
		a.AutoPick = domain.EffectiveAutoPick(autoPickState, domain.EffectiveAccountBillingTier(a))
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ListOwnerQuotas(ctx context.Context, ownerUserID int64) ([]domain.QuotaWindow, error) {
	return NewOrchestrationRepo(r.pool).ListQuotasByOwner(ctx, ownerUserID)
}

func (r *WorkerRepo) ListOwnerInstallations(ctx context.Context, ownerUserID int64) ([]domain.Installation, error) {
	return NewOrchestrationRepo(r.pool).ListInstallationsByOwner(ctx, ownerUserID)
}

func (r *WorkerRepo) ListOpenSessionsForArbitration(ctx context.Context, ownerUserID int64) ([]domain.ArbitrationSession, error) {
	return NewOrchestrationRepo(r.pool).ListOpenSessionsForArbitration(ctx, ownerUserID)
}

func (r *WorkerRepo) ListProviderLastLaunches(ctx context.Context, ownerUserID int64) ([]domain.ProviderLastLaunch, error) {
	return NewOrchestrationRepo(r.pool).ListProviderLastLaunches(ctx, ownerUserID)
}

func (r *WorkerRepo) ListUserLevelOverrides(ctx context.Context, ownerUserID int64) ([]domain.UserLevelOverride, error) {
	return NewOrchestrationRepo(r.pool).ListUserLevelOverrides(ctx, ownerUserID)
}

func (r *WorkerRepo) ListUserLevelModelChoices(ctx context.Context, ownerUserID int64) ([]domain.LevelModelChoice, error) {
	return NewOrchestrationRepo(r.pool).ListUserLevelModelChoices(ctx, ownerUserID)
}

// ListRecentProviderLaunchOutcomes returns finished launch actions for an owner
// since a timestamp so the domain can detect providers suffering repeated launch
// failures. Emergency-switch launches are excluded so they cannot feed back into
// the repeated-failure trigger or the relay circuit breaker (#342).
func (r *WorkerRepo) ListRecentProviderLaunchOutcomes(
	ctx context.Context,
	ownerUserID int64,
	since time.Time,
) ([]domain.ProviderLaunchOutcome, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT COALESCE(NULLIF(lower(ta.provider), ''), ''),
		       COALESCE(i.tool, ''),
		       COALESCE(a.parameters->>'tool', ''),
		       a.state,
		       a.result,
		       COALESCE(a.finished_at, a.requested_at)
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines m ON m.id = i.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = COALESCE(a.target_tool_account_id, i.tool_account_id)
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.state IN ('done', 'failed')
		  AND COALESCE(a.finished_at, a.requested_at) >= $2
		  AND COALESCE(a.parameters->>'credit_switch', '') <> 'true'
		  AND (
		      (m.owner_user_id = $1 AND m.retired_at IS NULL)
		      OR ta.owner_user_id = $1
		  )
		ORDER BY COALESCE(a.finished_at, a.requested_at) DESC, a.id DESC
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list recent provider launch outcomes for user %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	var out []domain.ProviderLaunchOutcome
	for rows.Next() {
		var (
			provider   string
			instTool   string
			paramTool  string
			state      string
			result     []byte
			finishedAt time.Time
		)
		if err := rows.Scan(&provider, &instTool, &paramTool, &state, &result, &finishedAt); err != nil {
			return nil, fmt.Errorf("scan provider launch outcome: %w", err)
		}
		if provider == "" {
			provider = domain.ToolProvider(instTool)
		}
		if provider == "" {
			provider = domain.ToolProvider(paramTool)
		}
		if provider == "" {
			continue
		}
		succeeded := state == domain.ActionStateDone && !domain.LaunchCompletedWithoutSession(state, result)
		out = append(out, domain.ProviderLaunchOutcome{
			Provider:   provider,
			Succeeded:  succeeded,
			FinishedAt: finishedAt,
		})
	}
	return out, rows.Err()
}

// ListRecentCreditSwitches returns non-abandoned automatic credit switches for
// ownerUserID requested after since, with each switch's resolved target provider.
func (r *WorkerRepo) ListRecentCreditSwitches(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.RecentCreditSwitch, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT COALESCE(lower(ta.provider), ''),
		       COALESCE(inst.tool, ''),
		       COALESCE(h.parameters->>'tool', ''),
		       h.requested_at
		FROM handoffs h
		LEFT JOIN actions act ON act.id = h.action_id
		LEFT JOIN installations inst ON inst.id = act.target_installation_id
		LEFT JOIN tool_accounts ta ON ta.id = COALESCE(act.target_tool_account_id, inst.tool_account_id)
		WHERE h.owner_user_id = $1
		  AND h.trigger_kind = 'auto'
		  AND h.state <> 'abandoned'
		  AND h.parameters->>'credit_switch' = 'true'
		  AND h.requested_at > $2
		ORDER BY h.requested_at DESC
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list recent credit switches: %w", err)
	}
	defer rows.Close()

	var out []domain.RecentCreditSwitch
	for rows.Next() {
		var (
			provider    string
			instTool    string
			paramTool   string
			requestedAt time.Time
		)
		if err := rows.Scan(&provider, &instTool, &paramTool, &requestedAt); err != nil {
			return nil, fmt.Errorf("scan recent credit switch: %w", err)
		}
		if provider == "" {
			provider = domain.ToolProvider(instTool)
		}
		if provider == "" {
			provider = domain.ToolProvider(paramTool)
		}
		if provider == "" {
			continue
		}
		out = append(out, domain.RecentCreditSwitch{
			TargetProvider: provider,
			SwitchedAt:     requestedAt.UTC(),
		})
	}
	return out, rows.Err()
}

// CreditPauseNoticeAlreadyPosted reports whether a credit-pause system message
// for (threadID, provider, resetCycle) has already been inserted in messages.
func (r *WorkerRepo) CreditPauseNoticeAlreadyPosted(ctx context.Context, threadID int64, provider, resetCycle string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages
			WHERE thread_id = $1
			  AND kind = 'system'
			  AND deleted_at IS NULL
			  AND event = 'invited'
			  AND event_data->>'by' = 'credit_exhausted'
			  AND lower(COALESCE(event_data->>'provider', '')) = $2
			  AND event_data->>'reset_cycle' = $3
		)
	`, threadID, strings.ToLower(strings.TrimSpace(provider)), resetCycle).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check credit pause notice posted: %w", err)
	}
	return exists, nil
}

func (r *WorkerRepo) ListOpenCreditSessions(ctx context.Context, ownerUserID int64) ([]ports.WorkerCreditSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, listOpenCreditSessionsSQL, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list open credit sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerCreditSession
	for rows.Next() {
		var cs ports.WorkerCreditSession
		if err := rows.Scan(
			&cs.SessionID, &cs.AgentID, &cs.AgentName, &cs.AgentType,
			&cs.MachineID, &cs.MachineName, &cs.OwnerUserID,
			&cs.Code, &cs.Role, &cs.Adapter, &cs.ToolAccountID, &cs.Model, &cs.Reasoning,
			&cs.Repo, &cs.CWD, &cs.SessionKey,
			&cs.StartedAt, &cs.AutoSuccessorExcluded,
			&cs.LastOwnMessageAt, &cs.WaitingSince, &cs.WaitingThreadIDs,
			&cs.ActiveHandoffID, &cs.ActiveHandoffState,
			&cs.AlreadyRelayed, &cs.CreditSwitchedLineage, &cs.HasPendingTerminate,
			&cs.LastAbandonedAt, &cs.LastGlobalAutoAt,
			&cs.HasHumanThread,
			&cs.LaunchedByAgora, &cs.LaunchOriginThreadID, &cs.LaunchBrief,
			&cs.NeverWorked,
		); err != nil {
			return nil, fmt.Errorf("scan credit session: %w", err)
		}
		cs.HasActiveHandoff = cs.ActiveHandoffID != nil
		out = append(out, cs)
	}
	return out, rows.Err()
}

// listOpenCreditSessionsSQL gathers, for one owner, every open non-human session
// with its credit-switch lineage, handoff and termination state, message waits
// and launch origin.
const listOpenCreditSessionsSQL = `

		WITH RECURSIVE switched AS (
		    SELECT h.successor_session_id AS id
		    FROM handoffs h
		    WHERE h.successor_session_id IS NOT NULL
		      AND h.parameters->>'credit_switch' = 'true'
		    UNION
		    SELECT h.successor_session_id
		    FROM handoffs h
		    JOIN switched sw ON sw.id = h.session_id
		    WHERE h.successor_session_id IS NOT NULL
		)
		SELECT s.id, a.id, a.name, a.agent_type, m.id, m.name, m.owner_user_id,
		       s.code, COALESCE(s.role, ''), s.adapter, s.tool_account_id, COALESCE(s.model, ''), COALESCE(s.reasoning, ''),
		       COALESCE(a.repo, ''), COALESCE(s.cwd, ''), COALESCE(s.session_key, ''),
		       s.started_at, s.auto_successor_excluded,
		       own.at, waiting.since, waiting.thread_ids,
		       h.id, COALESCE(h.state, ''),
		       EXISTS (
		           SELECT 1 FROM handoffs hd
		           WHERE hd.session_id = s.id AND hd.state = 'done'
		       ),
		       s.id IN (SELECT id FROM switched),
		       EXISTS (
		           SELECT 1 FROM actions ta
		           WHERE ta.target_session_id = s.id
		             AND ta.type IN ('agora/session.terminate', 'terminate')
		             AND ta.state IN ('requested', 'in_progress')
		       ),
		       (SELECT MAX(ha.abandoned_at) FROM handoffs ha
		        WHERE ha.session_id = s.id
		          AND ha.state = 'abandoned'
		          AND ha.trigger_kind = 'auto'),
		       (SELECT MAX(hg.requested_at) FROM handoffs hg
		        WHERE hg.trigger_kind = 'auto'),
		       EXISTS (
		           SELECT 1
		           FROM thread_participants tp1
		           JOIN threads t ON t.id = tp1.thread_id
		           JOIN thread_participants tp2 ON tp2.thread_id = t.id
		           JOIN agents ah ON ah.id = tp2.agent_id
		           WHERE tp1.session_id = s.id
		             AND t.state = 'open'
		             AND ah.agent_type = 'human'
		       ),
		       EXISTS (
		           SELECT 1 FROM actions la
		           WHERE la.target_session_id = s.id
		             AND la.type IN ('agora/host.session.spawn', 'launch')
		       ),
		       (SELECT la.origin_thread_id FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1),
		       COALESCE((SELECT la.parameters->>'brief' FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1), ''),
		       NOT EXISTS (
		           SELECT 1 FROM messages msg
		           WHERE msg.author_session = s.id
		             AND msg.deleted_at IS NULL
		             AND msg.kind <> 'system'
		       )
		       AND NOT EXISTS (
		           SELECT 1 FROM session_metrics sm
		           WHERE sm.session_id = s.id
		             AND COALESCE(sm.tokens_request_count, 0) > 0
		       )
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN handoffs h ON h.session_id = s.id AND h.state IN ('handoff_note', 'launch')
		LEFT JOIN LATERAL (
		    SELECT MAX(msg.created_at) AS at
		    FROM messages msg
		    WHERE msg.author_session = s.id
		      AND msg.deleted_at IS NULL
		      AND msg.kind <> 'system'
		) own ON TRUE
		LEFT JOIN LATERAL (
		    SELECT MAX(msg.created_at) AS since,
		           ARRAY_AGG(DISTINCT msg.thread_id) FILTER (WHERE tp.session_id = s.id) AS thread_ids
		    FROM thread_participants tp
		    JOIN threads t ON t.id = tp.thread_id
		    JOIN messages msg ON msg.thread_id = t.id
		    WHERE tp.agent_id = a.id
		      AND (tp.session_id IS NULL OR tp.session_id = s.id)
		      AND t.state = 'open'
		      AND msg.created_at > COALESCE(own.at, s.started_at)
		      AND msg.deleted_at IS NULL
		      AND (msg.kind <> 'system' OR msg.event = 'wake')
		      AND (msg.author_session IS NULL OR msg.author_session <> s.id)
		) waiting ON TRUE
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		ORDER BY s.id DESC
	
`

// ListHeldMessages dates, per open session of an owner, the latest message or wake-up
// since a date that was not delivered to it, with the threads it is in where one is held.
func (r *WorkerRepo) ListHeldMessages(ctx context.Context, ownerUserID int64, since time.Time) (map[int64]ports.WorkerHeldMessages, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, MAX(msg.created_at),
		       ARRAY_AGG(DISTINCT msg.thread_id) FILTER (WHERE tp.session_id = s.id)
		FROM messages msg
		JOIN thread_participants tp ON tp.thread_id = msg.thread_id AND msg.id > tp.reads_from
		JOIN sessions s ON s.agent_id = tp.agent_id
		               AND (tp.session_id IS NULL OR tp.session_id = s.id)
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		  AND msg.created_at > $2
		  AND msg.created_at > s.started_at
		  AND msg.deleted_at IS NULL
		  AND msg.archived_at IS NULL
		  AND (msg.kind <> 'system' OR msg.event = 'wake')
		  AND COALESCE(msg.author_session, 0) <> s.id
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_receipts tr
		      WHERE tr.session_id = s.id
		        AND tr.thread_id = msg.thread_id
		        AND tr.received_upto >= msg.id
		  )
		GROUP BY s.id
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list held messages: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]ports.WorkerHeldMessages)
	for rows.Next() {
		var (
			id   int64
			held ports.WorkerHeldMessages
		)
		if err := rows.Scan(&id, &held.Since, &held.ThreadIDs); err != nil {
			return nil, fmt.Errorf("scan held messages: %w", err)
		}
		out[id] = held
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ListInventoryChoicesByMachine(ctx context.Context, machineID int64) ([]domain.InventoryChoice, error) {
	return NewOrchestrationRepo(r.pool).ListInventoryChoicesByMachine(ctx, machineID)
}

func (r *WorkerRepo) CreateAutoHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var paramsArg any
	if len(h.Parameters) > 0 {
		paramsArg = h.Parameters
	}
	var notePtr *string
	if h.HandoffNote != "" {
		notePtr = &h.HandoffNote
	}
	var reasonPtr *string
	if h.Reason != "" {
		reasonPtr = &h.Reason
	}
	var reqNamePtr *string
	if h.RequesterName != "" {
		reqNamePtr = &h.RequesterName
	}

	err := q.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state,
			requester_kind, requester_agent_id, requester_session_id,
			requester_handle, requester_name, owner_user_id,
			parameters, handoff_note, action_id, reason,
			requested_at, due_at, deposited_at, trigger_kind
		) VALUES (
			$1, $2, $3,
			$4, $5, $6,
			$7, $8, $9,
			$10, $11, $12, $13,
			$14, $15, $16, $17
		)
		RETURNING id
	`,
		h.SessionID, h.AgentID, h.State,
		h.RequesterKind, h.RequesterAgentID, h.RequesterSessionID,
		h.RequesterHandle, reqNamePtr, h.OwnerUserID,
		paramsArg, notePtr, h.ActionID, reasonPtr,
		h.RequestedAt, h.DueAt, h.DepositedAt, h.TriggerKind,
	).Scan(&h.ID)
	if err != nil {
		return domain.Handoff{}, fmt.Errorf("create auto handoff: %w", err)
	}
	return h, nil
}

func (r *WorkerRepo) UpdateHandoffRescueLaunch(ctx context.Context, handoffID int64, note string, actionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	dueAt := now.Add(15 * time.Minute)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'launch',
		    handoff_note = $1,
		    action_id = $2,
		    deposited_at = $3,
		    due_at = $4,
		    parameters = COALESCE(parameters, '{}'::jsonb) || '{"credit_switch": true}'::jsonb
		WHERE id = $5 AND state = 'handoff_note'
	`, note, actionID, now, dueAt, handoffID)
	if err != nil {
		return false, fmt.Errorf("update handoff %d rescue launch: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) CreateWorkerAction(ctx context.Context, a domain.Action) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var paramsArg any
	if len(a.Parameters) > 0 {
		paramsArg = a.Parameters
	}
	depth := a.Depth
	if depth < 1 {
		depth = 1
	}
	state := a.State
	if state == "" {
		state = domain.ActionStateRequested
	}
	err := q.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, target_installation_id, target_tool_account_id,
			requester_kind, requester_agent_id, requester_session_id, requester_handle,
			origin_thread_id, parent_action_id, depth, state, parameters, requested_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING id
	`,
		a.Type, a.TargetSessionID, a.TargetInstallationID, a.TargetToolAccountID,
		a.RequesterKind, a.RequesterAgentID, a.RequesterSessionID, a.RequesterHandle,
		a.OriginThreadID, a.ParentActionID, depth, state, paramsArg, a.RequestedAt,
	).Scan(&a.ID)
	if err != nil {
		return domain.Action{}, fmt.Errorf("create worker action: %w", err)
	}
	a.Depth = depth
	a.State = state
	return a, nil
}

func (r *WorkerRepo) FindSpawnActionForSession(ctx context.Context, sessionID, machineID int64, sessionKey string) (domain.Action, error) {
	return NewOrchestrationRepo(r.pool).FindSpawnActionForSession(ctx, sessionID, machineID, sessionKey)
}
