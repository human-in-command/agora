package postgres

import (
	"context"
	"fmt"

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

// ListLaunchInstallations returns active-machine installations and their
// linked tool-account providers for userID.
func (r *UIRepo) ListLaunchInstallations(ctx context.Context, userID int64) ([]ports.LaunchInstallationRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT m.id, m.name, i.id, i.tool, i.version, i.capabilities, i.measured_at, COALESCE(lower(ta.provider), '')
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
	for rows.Next() {
		var row ports.LaunchInstallationRow
		if err := rows.Scan(
			&row.Installation.MachineID,
			&row.Installation.MachineName,
			&row.Installation.ID,
			&row.Installation.Tool,
			&row.Version,
			&row.Installation.Capabilities,
			&row.Installation.MeasuredAt,
			&row.AccountProvider,
		); err != nil {
			return nil, fmt.Errorf("scan launch offer: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launch offers: %w", err)
	}
	return out, nil
}
