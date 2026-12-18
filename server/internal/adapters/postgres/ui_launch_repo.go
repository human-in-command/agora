package postgres

import (
	"context"
	"fmt"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.UILaunchRepository = (*UIRepo)(nil)

// ListLaunchInventoryChoices returns tool and repository inventory choices on
// active machines owned by userID.
func (r *UIRepo) ListLaunchInventoryChoices(ctx context.Context, userID int64) ([]ports.LaunchInventoryChoice, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT ic.machine_id, ic.kind, ic.key, ic.state
		FROM inventory_choices ic
		JOIN machines m ON m.id = ic.machine_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		  AND ic.kind IN ('tool', 'repository')
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query launch inventory choices: %w", err)
	}
	defer rows.Close()

	choices := make([]ports.LaunchInventoryChoice, 0)
	for rows.Next() {
		var c ports.LaunchInventoryChoice
		if err := rows.Scan(&c.MachineID, &c.Kind, &c.Key, &c.State); err != nil {
			return nil, fmt.Errorf("scan launch inventory choice: %w", err)
		}
		choices = append(choices, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launch inventory choices: %w", err)
	}
	return choices, nil
}

// ListSuspendedProviders returns the lower-cased provider keys that are
// confirmed suspended for userID.
func (r *UIRepo) ListSuspendedProviders(ctx context.Context, userID int64) (map[string]bool, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT DISTINCT lower(ta.provider)
		FROM tool_accounts ta
		JOIN tool_account_choices tac
		  ON tac.tool_account_id = ta.id AND tac.kind = 'suspended' AND tac.state = 'confirmed'
		WHERE ta.owner_user_id = $1
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query suspended providers: %w", err)
	}
	defer rows.Close()

	suspended := make(map[string]bool)
	for rows.Next() {
		var prov string
		if err := rows.Scan(&prov); err != nil {
			return nil, fmt.Errorf("scan suspended provider: %w", err)
		}
		suspended[prov] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate suspended providers: %w", err)
	}
	return suspended, nil
}

// UserHasAnyThread reports whether the user owns a thread or participates
// in one through one of their agents, open or closed (#1039).
func (r *UIRepo) UserHasAnyThread(ctx context.Context, userID int64) (bool, error) {
	var has bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM threads t WHERE t.owner_user_id = $1)
		    OR EXISTS(
		        SELECT 1
		        FROM thread_participants tp
		        JOIN agents a ON a.id = tp.agent_id
		        WHERE a.user_id = $1
		    )
	`, userID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("check user threads: %w", err)
	}
	return has, nil
}

// ListLaunchMachines returns the user's active machines with their latest
// connector activity (installations measured_at, tokens last_used_at) and
// declared installation count (#1039).
func (r *UIRepo) ListLaunchMachines(ctx context.Context, userID int64) ([]ports.LaunchMachineRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT m.id, m.name, m.kind,
		       GREATEST(MAX(i.measured_at), MAX(mt.last_used_at)),
		       COUNT(DISTINCT i.id)
		FROM machines m
		LEFT JOIN installations i ON i.machine_id = m.id
		LEFT JOIN machine_tokens mt ON mt.machine_id = m.id AND mt.revoked_at IS NULL
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		GROUP BY m.id, m.name, m.kind
		ORDER BY m.name ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query launch machines: %w", err)
	}
	defer rows.Close()

	out := make([]ports.LaunchMachineRow, 0)
	for rows.Next() {
		var row ports.LaunchMachineRow
		if err := rows.Scan(&row.MachineID, &row.Name, &row.Kind, &row.LastActivityAt, &row.Installations); err != nil {
			return nil, fmt.Errorf("scan launch machine: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launch machines: %w", err)
	}
	return out, nil
}

// ListLaunchInstallations returns active-machine installations and their
// linked tool-account providers (including multi-account installation_accounts)
// for userID.
func (r *UIRepo) ListLaunchInstallations(ctx context.Context, userID int64) ([]ports.LaunchInstallationRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT m.id, m.name, i.id, i.tool, i.version, i.tool_account_id, i.capabilities, i.measured_at,
		       COALESCE(lower(ta.provider), ''), COALESCE(ta.label, '')
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = i.tool_account_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY m.name ASC, i.tool ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query launch offers: %w", err)
	}
	defer rows.Close()

	out := make([]ports.LaunchInstallationRow, 0)
	instIDs := make([]int64, 0)
	for rows.Next() {
		var row ports.LaunchInstallationRow
		if err := rows.Scan(
			&row.Installation.MachineID,
			&row.Installation.MachineName,
			&row.Installation.ID,
			&row.Installation.Tool,
			&row.Version,
			&row.Installation.ToolAccountID,
			&row.Installation.Capabilities,
			&row.Installation.MeasuredAt,
			&row.AccountProvider,
			&row.AccountLabel,
		); err != nil {
			return nil, fmt.Errorf("scan launch offer: %w", err)
		}
		instIDs = append(instIDs, row.Installation.ID)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launch offers: %w", err)
	}
	if len(instIDs) == 0 {
		return out, nil
	}
	accRows, err := r.q(ctx).Query(ctx, `
		SELECT ia.installation_id, ia.tool_account_id, ta.provider, COALESCE(ta.label, ''), ia.models
		FROM installation_accounts ia
		JOIN tool_accounts ta ON ta.id = ia.tool_account_id
		WHERE ia.installation_id = ANY($1::bigint[])
		ORDER BY ia.installation_id ASC, ia.tool_account_id ASC
	`, instIDs)
	if err != nil {
		return nil, fmt.Errorf("query launch installation accounts: %w", err)
	}
	defer accRows.Close()
	byInst := make(map[int64][]domain.InstallationAccount, len(instIDs))
	for accRows.Next() {
		var ia domain.InstallationAccount
		if err := accRows.Scan(&ia.InstallationID, &ia.ToolAccountID, &ia.Provider, &ia.Label, &ia.Models); err != nil {
			return nil, fmt.Errorf("scan launch installation account: %w", err)
		}
		byInst[ia.InstallationID] = append(byInst[ia.InstallationID], ia)
	}
	if err := accRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launch installation accounts: %w", err)
	}
	for i := range out {
		accs := byInst[out[i].Installation.ID]
		if len(accs) == 0 {
			continue
		}
		defID := int64(0)
		if out[i].Installation.ToolAccountID != nil {
			defID = *out[i].Installation.ToolAccountID
		}
		ordered := make([]domain.InstallationAccount, 0, len(accs))
		for _, ia := range accs {
			if defID > 0 && ia.ToolAccountID == defID {
				ia.IsDefault = true
				ordered = append([]domain.InstallationAccount{ia}, ordered...)
			} else {
				ordered = append(ordered, ia)
			}
		}
		out[i].Installation.Accounts = ordered
	}
	return out, nil
}
