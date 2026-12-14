package postgres

import (
	"context"
	"fmt"

	"agora/server/internal/ports"
)

var _ ports.MachineOverviewRepository = (*MachineRepo)(nil)

// ListOverviewMachines lists active non-operator machines visible to the caller.
func (r *MachineRepo) ListOverviewMachines(ctx context.Context, platformAdmin bool, userID int64) ([]ports.OverviewMachineRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT m.id, m.name, m.kind, m.system, m.capabilities, m.owner_user_id, u.login, m.launches_elsewhere
		FROM machines m
		JOIN users u ON u.id = m.owner_user_id
		WHERE m.retired_at IS NULL AND m.kind = 'machine' AND NOT m.is_operator
		  AND ($1::boolean OR m.owner_user_id = $2)
		ORDER BY m.name ASC
	`, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list overview machines: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewMachineRow
	for rows.Next() {
		var mr ports.OverviewMachineRow
		if err := rows.Scan(&mr.ID, &mr.Name, &mr.Kind, &mr.System, &mr.Capabilities, &mr.OwnerUserID, &mr.OwnerLogin, &mr.LaunchesElsewhere); err != nil {
			return nil, fmt.Errorf("scan overview machine: %w", err)
		}
		out = append(out, mr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overview machines: %w", err)
	}
	return out, nil
}

// ListMachineInventoryChoices lists inventory_choices for the given machines in decision order.
func (r *MachineRepo) ListMachineInventoryChoices(ctx context.Context, machineIDs []int64) ([]ports.MachineInventoryChoiceRow, error) {
	if len(machineIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT machine_id, kind, key, state
		FROM inventory_choices
		WHERE machine_id = ANY($1::bigint[])
		ORDER BY decided_at, id
	`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("list machine inventory choices: %w", err)
	}
	defer rows.Close()

	var out []ports.MachineInventoryChoiceRow
	for rows.Next() {
		var row ports.MachineInventoryChoiceRow
		if err := rows.Scan(&row.MachineID, &row.Kind, &row.Key, &row.State); err != nil {
			return nil, fmt.Errorf("scan machine inventory choice: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machine inventory choices: %w", err)
	}
	return out, nil
}

// ListMachineIgnoredRepos lists ignored_repositories for the given machines.
func (r *MachineRepo) ListMachineIgnoredRepos(ctx context.Context, machineIDs []int64) ([]ports.MachineIgnoredRepoRow, error) {
	if len(machineIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT machine_id, key
		FROM ignored_repositories
		WHERE machine_id = ANY($1::bigint[])
	`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("list machine ignored repos: %w", err)
	}
	defer rows.Close()

	var out []ports.MachineIgnoredRepoRow
	for rows.Next() {
		var row ports.MachineIgnoredRepoRow
		if err := rows.Scan(&row.MachineID, &row.Key); err != nil {
			return nil, fmt.Errorf("scan machine ignored repo: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machine ignored repos: %w", err)
	}
	return out, nil
}

// ListOverviewToolAccountChoices lists manual_only, suspended, and auto_pick choices visible to the caller.
func (r *MachineRepo) ListOverviewToolAccountChoices(ctx context.Context, platformAdmin bool, userID int64) ([]ports.OverviewToolAccountChoiceRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tac.tool_account_id, tac.kind, tac.state
		FROM tool_account_choices tac
		JOIN tool_accounts ta ON ta.id = tac.tool_account_id
		WHERE tac.kind IN ('manual_only', 'suspended', 'auto_pick')
		  AND ($1::boolean OR ta.owner_user_id = $2)
	`, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list overview tool account choices: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewToolAccountChoiceRow
	for rows.Next() {
		var row ports.OverviewToolAccountChoiceRow
		if err := rows.Scan(&row.ToolAccountID, &row.Kind, &row.State); err != nil {
			return nil, fmt.Errorf("scan overview tool account choice: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overview tool account choices: %w", err)
	}
	return out, nil
}

// ListOverviewQuotas lists quota rows for tool accounts visible to the caller.
func (r *MachineRepo) ListOverviewQuotas(ctx context.Context, platformAdmin bool, userID int64) ([]ports.OverviewQuotaRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT q.tool_account_id, q.scope, q.window_name, q.utilization,
		       q.resets_at, q.measured_at, q.source, q.reliability, q.machine
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ($1::boolean OR ta.owner_user_id = $2)
		ORDER BY q.tool_account_id ASC, q.scope ASC, q.window_name ASC
	`, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list overview quotas: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewQuotaRow
	for rows.Next() {
		var row ports.OverviewQuotaRow
		if err := rows.Scan(
			&row.ToolAccountID, &row.Scope, &row.WindowName, &row.Utilization,
			&row.ResetsAt, &row.MeasuredAt, &row.Source, &row.Reliability, &row.Machine,
		); err != nil {
			return nil, fmt.Errorf("scan overview quota: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overview quotas: %w", err)
	}
	return out, nil
}

// ListOverviewToolAccountAliases lists tool_account_aliases for tool accounts visible to the caller.
func (r *MachineRepo) ListOverviewToolAccountAliases(ctx context.Context, platformAdmin bool, userID int64) ([]ports.OverviewAccountAliasRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT taa.tool_account_id, taa.machine, taa.set_at, taa.set_by_user
		FROM tool_account_aliases taa
		JOIN tool_accounts ta ON ta.id = taa.tool_account_id
		WHERE ($1::boolean OR ta.owner_user_id = $2)
		ORDER BY taa.machine ASC
	`, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list overview tool account aliases: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewAccountAliasRow
	for rows.Next() {
		var row ports.OverviewAccountAliasRow
		if err := rows.Scan(&row.ToolAccountID, &row.Machine, &row.SetAt, &row.SetByUser); err != nil {
			return nil, fmt.Errorf("scan overview tool account alias: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overview tool account aliases: %w", err)
	}
	return out, nil
}

// ListOverviewToolAccounts lists tool_accounts visible to the caller.
func (r *MachineRepo) ListOverviewToolAccounts(ctx context.Context, platformAdmin bool, userID int64) ([]ports.OverviewToolAccountRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, provider, label, type, billing_tier, COALESCE(billing_tier_override, ''), billing_tier_override_at,
		       COALESCE(preferred_tool, ''), key, capabilities, created_at
		FROM tool_accounts
		WHERE ($1::boolean OR owner_user_id = $2)
		ORDER BY id ASC
	`, platformAdmin, userID)
	if err != nil {
		return nil, fmt.Errorf("list overview tool accounts: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewToolAccountRow
	for rows.Next() {
		var row ports.OverviewToolAccountRow
		if err := rows.Scan(
			&row.ID, &row.Provider, &row.Label, &row.Type, &row.BillingTier,
			&row.BillingTierOverride, &row.BillingTierOverrideAt, &row.PreferredTool,
			&row.Key, &row.Capabilities, &row.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan overview tool account: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overview tool accounts: %w", err)
	}
	return out, nil
}

// ListMachineConfirmedRoots lists confirmed root paths for a machine.
func (r *MachineRepo) ListMachineConfirmedRoots(ctx context.Context, machineID int64) ([]string, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT key FROM inventory_choices
		WHERE machine_id = $1 AND kind = 'root' AND state = 'confirmed'
		ORDER BY key ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list machine confirmed roots: %w", err)
	}
	defer rows.Close()

	roots := make([]string, 0)
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan machine confirmed root: %w", err)
		}
		roots = append(roots, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machine confirmed roots: %w", err)
	}
	return roots, nil
}

// GetMachineTokenActivity returns the latest active token timestamp and whether all tokens are revoked.
func (r *MachineRepo) GetMachineTokenActivity(ctx context.Context, machineID int64) (ports.MachineTokenActivityRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	var row ports.MachineTokenActivityRow
	err := q.QueryRow(ctx, `
		SELECT MAX(last_used_at) FILTER (WHERE revoked_at IS NULL),
		       COUNT(*) > 0 AND COUNT(*) FILTER (WHERE revoked_at IS NULL) = 0
		FROM machine_tokens
		WHERE machine_id = $1
	`, machineID).Scan(&row.LastUsedAt, &row.AccessCut)
	if err != nil {
		return ports.MachineTokenActivityRow{}, fmt.Errorf("get machine token activity: %w", err)
	}
	return row, nil
}

// ListMachineOverviewInstallations lists installations for a machine ordered by tool.
func (r *MachineRepo) ListMachineOverviewInstallations(ctx context.Context, machineID int64) ([]ports.OverviewInstallationRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, tool, version, tool_account_id, capabilities, measured_at,
		       tested_min_version, tested_max_version, compat_status
		FROM installations
		WHERE machine_id = $1
		ORDER BY tool ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list machine overview installations: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewInstallationRow
	for rows.Next() {
		var row ports.OverviewInstallationRow
		if err := rows.Scan(
			&row.ID, &row.Tool, &row.Version, &row.ToolAccountID, &row.Capabilities,
			&row.MeasuredAt, &row.TestedMinVersion, &row.TestedMaxVersion, &row.CompatStatus,
		); err != nil {
			return nil, fmt.Errorf("scan machine overview installation: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machine overview installations: %w", err)
	}
	return out, nil
}

// ListMachineOpenSessions lists open sessions with deliverer and metrics for a machine.
func (r *MachineRepo) ListMachineOpenSessions(ctx context.Context, machineID int64, machineName string) ([]ports.OverviewMachineSessionRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.code, COALESCE(s.role, ''), a.name, a.name || '@' || $2, a.agent_type,
		       COALESCE(s.adapter, a.agent_type), COALESCE(NULLIF(a.repo, ''), 'aucun'),
		       s.started_at, s.last_seen_at, s.wake_mode, s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, ''), s.shell, s.model,
		       s.capabilities, COALESCE(sd.deliverer, s.deliverer), sd.heartbeat_at,
		       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE a.machine_id = $1 AND s.ended_at IS NULL
		ORDER BY s.id ASC
	`, machineID, machineName)
	if err != nil {
		return nil, fmt.Errorf("list machine open sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.OverviewMachineSessionRow
	for rows.Next() {
		var row ports.OverviewMachineSessionRow
		if err := rows.Scan(
			&row.SessionID, &row.Code, &row.Role, &row.AgentName, &row.Handle, &row.AgentType,
			&row.Adapter, &row.Repo, &row.StartedAt, &row.LastSeenAt, &row.WakeMode,
			&row.ToolAccountID, &row.AccountProvider, &row.AccountLabel, &row.Shell, &row.Model, &row.Capabilities, &row.Deliverer,
			&row.HeartbeatAt, &row.ContextUsed, &row.ContextMax, &row.Nature,
			&row.MetricState, &row.MetricReason, &row.MeasuredAt, &row.MeasuredFor,
		); err != nil {
			return nil, fmt.Errorf("scan machine open session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machine open sessions: %w", err)
	}
	return out, nil
}
