package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.SessionCapabilitiesRepository = (*SessionRepo)(nil)

// GetSessionCapabilitiesRow loads the session, agent, machine, installation,
// and metrics columns needed to compute effective capabilities.
func (r *SessionRepo) GetSessionCapabilitiesRow(ctx context.Context, sessionID int64) (ports.SessionCapabilitiesRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	var row ports.SessionCapabilitiesRow
	err := q.QueryRow(ctx, `
		SELECT s.id, s.code, a.name, a.agent_type,
		       m.id, m.name, m.owner_user_id,
		       s.wake_mode, s.started_at, s.last_seen_at, s.ended_at,
		       s.tool_account_id, s.model, s.reasoning, s.capabilities,
		       COALESCE(sd.deliverer, s.deliverer),
		       sm.context_used, sm.context_max,
		       sm.tokens_input, sm.tokens_output, sm.tokens_cache_read, sm.tokens_cache_write,
		       sm.tokens_request_count, sm.tokens_at,
		       sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
		       m.capabilities, inst.capabilities
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN installations inst ON inst.machine_id = m.id AND LOWER(inst.tool) = LOWER(a.agent_type)
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.id = $1
	`, sessionID).Scan(
		&row.SessionID, &row.Code, &row.AgentName, &row.AgentType,
		&row.MachineID, &row.MachineName, &row.OwnerUserID,
		&row.WakeMode, &row.StartedAt, &row.LastSeenAt, &row.EndedAt,
		&row.ToolAccountID, &row.Model, &row.Reasoning, &row.CapabilitiesRaw,
		&row.Deliverer,
		&row.ContextUsed, &row.ContextMax,
		&row.TokensInput, &row.TokensOutput, &row.TokensCacheRead, &row.TokensCacheWrite,
		&row.TokensRequestCount, &row.TokensAt,
		&row.MetricNature, &row.MetricState, &row.MetricReason, &row.MeasuredAt, &row.MeasuredFor,
		&row.MachineCapsRaw, &row.InstallationCapsRaw,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.SessionCapabilitiesRow{}, domain.ErrNotFound
		}
		return ports.SessionCapabilitiesRow{}, fmt.Errorf("query session capabilities %d: %w", sessionID, err)
	}
	return row, nil
}

// ResolveSessionToolAccount looks up the explicit tool account when set, or the
// owner's first account matching provider.
func (r *SessionRepo) ResolveSessionToolAccount(
	ctx context.Context,
	toolAccountID *int64,
	ownerUserID int64,
	provider string,
) (ports.SessionToolAccountSummary, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out ports.SessionToolAccountSummary
	var err error
	if toolAccountID != nil && *toolAccountID > 0 {
		err = q.QueryRow(ctx, `
			SELECT id, provider, label, capabilities FROM tool_accounts WHERE id = $1
		`, *toolAccountID).Scan(&out.ID, &out.Provider, &out.Label, &out.CapabilitiesRaw)
	} else if provider != "" && ownerUserID > 0 {
		err = q.QueryRow(ctx, `
			SELECT id, provider, label, capabilities
			FROM tool_accounts
			WHERE owner_user_id = $1 AND lower(provider) = lower($2)
			ORDER BY id ASC
			LIMIT 1
		`, ownerUserID, provider).Scan(&out.ID, &out.Provider, &out.Label, &out.CapabilitiesRaw)
	} else {
		return ports.SessionToolAccountSummary{}, false, nil
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.SessionToolAccountSummary{}, false, nil
		}
		return ports.SessionToolAccountSummary{}, false, fmt.Errorf("resolve session tool account: %w", err)
	}
	return out, out.ID > 0, nil
}

// ListInstallationDeclaredModelsRaw returns the raw models JSON declared by
// installations on machineID.
func (r *SessionRepo) ListInstallationDeclaredModelsRaw(ctx context.Context, machineID int64) ([]ports.InstallationDeclaredModelsRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT LOWER(tool), COALESCE(capabilities->'models', capabilities->'modeles')
		FROM installations
		WHERE machine_id = $1
		  AND (capabilities->'models' IS NOT NULL OR capabilities->'modeles' IS NOT NULL)
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list installation declared models for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	var out []ports.InstallationDeclaredModelsRow
	for rows.Next() {
		var item ports.InstallationDeclaredModelsRow
		if err := rows.Scan(&item.Tool, &item.ModelsRaw); err != nil {
			return nil, fmt.Errorf("scan installation declared models for machine %d: %w", machineID, err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installation declared models for machine %d: %w", machineID, err)
	}
	return out, nil
}

// ListToolAccountQuotas returns all recorded quota rows for toolAccountID.
func (r *SessionRepo) ListToolAccountQuotas(ctx context.Context, toolAccountID int64) ([]ports.SessionQuotaRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT scope, window_name, utilization, resets_at, measured_at
		FROM quotas
		WHERE tool_account_id = $1
		ORDER BY scope ASC, window_name ASC
	`, toolAccountID)
	if err != nil {
		return nil, fmt.Errorf("list quotas for tool account %d: %w", toolAccountID, err)
	}
	defer rows.Close()

	var out []ports.SessionQuotaRow
	for rows.Next() {
		var item ports.SessionQuotaRow
		if err := rows.Scan(&item.Scope, &item.WindowName, &item.Utilization, &item.ResetsAt, &item.MeasuredAt); err != nil {
			return nil, fmt.Errorf("scan quota for tool account %d: %w", toolAccountID, err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quotas for tool account %d: %w", toolAccountID, err)
	}
	return out, nil
}

// ListSessionLaunchedActions returns active spawn/launch actions requested by sessionID.
func (r *SessionRepo) ListSessionLaunchedActions(ctx context.Context, sessionID int64) ([]ports.SessionLaunchedActionRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT act.id, act.target_session_id, ls.code, ls.role,
		       act.origin_thread_id, t.subject, act.requested_at, ls.last_seen_at
		FROM actions act
		LEFT JOIN sessions ls ON ls.id = act.target_session_id
		LEFT JOIN threads t ON t.id = act.origin_thread_id
		WHERE act.requester_session_id = $1
		  AND act.type IN ('agora/host.session.spawn', 'launch', 'spawn')
		  AND act.state IN ('requested', 'pending', 'in_progress', 'done')
		  AND (ls.id IS NULL OR ls.ended_at IS NULL)
		ORDER BY act.requested_at ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list launched actions for session %d: %w", sessionID, err)
	}
	defer rows.Close()

	var out []ports.SessionLaunchedActionRow
	for rows.Next() {
		var item ports.SessionLaunchedActionRow
		if err := rows.Scan(
			&item.ActionID, &item.TargetSessionID, &item.TargetCode, &item.TargetRole,
			&item.ThreadID, &item.ThreadSubject, &item.RequestedAt, &item.LastActivityAt,
		); err != nil {
			return nil, fmt.Errorf("scan launched action for session %d: %w", sessionID, err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launched actions for session %d: %w", sessionID, err)
	}
	return out, nil
}
