package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.RepoApprovalRepository = (*MachineRepo)(nil)

// GetMachineOwnerUserID returns the owner_user_id for a machine, or domain.ErrNotFound.
func (r *MachineRepo) GetMachineOwnerUserID(ctx context.Context, machineID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ownerUserID int64
	err := q.QueryRow(ctx, `SELECT owner_user_id FROM machines WHERE id = $1`, machineID).Scan(&ownerUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("get machine owner user id: %w", err)
	}
	return ownerUserID, nil
}

// FindActiveMachineForApproval resolves an active non-retired machine target by
// (ownerUserID, machineName), by machineName alone, or by fallbackMachineID.
func (r *MachineRepo) FindActiveMachineForApproval(
	ctx context.Context,
	ownerUserID int64,
	machineName string,
	fallbackMachineID int64,
) (ports.MachineOwnerTarget, error) {
	q := QuerierFromContext(ctx, r.pool)
	var target ports.MachineOwnerTarget
	var err error
	switch {
	case machineName != "" && ownerUserID > 0:
		target.MachineName = machineName
		err = q.QueryRow(ctx, `
			SELECT id, owner_user_id
			FROM machines
			WHERE owner_user_id = $1 AND name = $2 AND retired_at IS NULL
			LIMIT 1
		`, ownerUserID, machineName).Scan(&target.MachineID, &target.OwnerUserID)
	case machineName != "":
		target.MachineName = machineName
		err = q.QueryRow(ctx, `
			SELECT id, owner_user_id
			FROM machines
			WHERE name = $1 AND retired_at IS NULL
			ORDER BY id ASC
			LIMIT 1
		`, machineName).Scan(&target.MachineID, &target.OwnerUserID)
	case fallbackMachineID > 0:
		err = q.QueryRow(ctx, `
			SELECT id, name, owner_user_id
			FROM machines
			WHERE id = $1 AND retired_at IS NULL
		`, fallbackMachineID).Scan(&target.MachineID, &target.MachineName, &target.OwnerUserID)
	default:
		return ports.MachineOwnerTarget{}, domain.ErrNotFound
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.MachineOwnerTarget{}, domain.ErrNotFound
	}
	if err != nil {
		return ports.MachineOwnerTarget{}, fmt.Errorf("find active machine for approval: %w", err)
	}
	return target, nil
}

// GetRepositoryInventoryChoiceState returns the state of a repository choice for a machine.
func (r *MachineRepo) GetRepositoryInventoryChoiceState(ctx context.Context, machineID int64, canonicalKey string) (string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var state string
	err := q.QueryRow(ctx, `
		SELECT state
		FROM inventory_choices
		WHERE machine_id = $1 AND kind = 'repository' AND key = $2
	`, machineID, canonicalKey).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get repository inventory choice state: %w", err)
	}
	return state, nil
}

// ListIgnoredRepoKeysForMachine returns all ignored repository keys for a machine.
func (r *MachineRepo) ListIgnoredRepoKeysForMachine(ctx context.Context, machineID int64) ([]string, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list ignored repo keys for machine: %w", err)
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan ignored repo key: %w", err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ignored repo keys: %w", err)
	}
	return keys, nil
}

// FindInstallationForRepoApproval finds the matching tool installation on a machine,
// falling back to the earliest installation on that machine if no tool matches.
func (r *MachineRepo) FindInstallationForRepoApproval(ctx context.Context, machineID int64, tool string) (ports.MachineInstallationCapsRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := ports.MachineInstallationCapsRow{MachineID: machineID}
	var err error
	if tool != "" {
		err = q.QueryRow(ctx, `
			SELECT id, capabilities
			FROM installations
			WHERE machine_id = $1 AND lower(tool) = lower($2)
			LIMIT 1
		`, machineID, tool).Scan(&row.ID, &row.Capabilities)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return ports.MachineInstallationCapsRow{}, fmt.Errorf("find installation by tool: %w", err)
		}
	}
	if err != nil || row.ID == 0 {
		err = q.QueryRow(ctx, `
			SELECT id, capabilities
			FROM installations
			WHERE machine_id = $1
			ORDER BY id ASC
			LIMIT 1
		`, machineID).Scan(&row.ID, &row.Capabilities)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.ID == 0) {
		return ports.MachineInstallationCapsRow{}, domain.ErrNotFound
	}
	if err != nil {
		return ports.MachineInstallationCapsRow{}, fmt.Errorf("find fallback installation: %w", err)
	}
	return row, nil
}

// UpdateInstallationCapabilities updates the JSONB capabilities payload for an installation.
func (r *MachineRepo) UpdateInstallationCapabilities(ctx context.Context, installationID int64, rawCaps []byte) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `UPDATE installations SET capabilities = $1 WHERE id = $2`, rawCaps, installationID); err != nil {
		return fmt.Errorf("update installation capabilities: %w", err)
	}
	return nil
}

// ListOwnedActiveMachineNames lists IDs and names of active non-retired machines owned by ownerUserID.
func (r *MachineRepo) ListOwnedActiveMachineNames(ctx context.Context, ownerUserID int64) ([]ports.OwnedMachineNameRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, name
		FROM machines
		WHERE owner_user_id = $1 AND retired_at IS NULL
		ORDER BY name ASC, id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owned active machine names: %w", err)
	}
	defer rows.Close()

	var out []ports.OwnedMachineNameRow
	for rows.Next() {
		var row ports.OwnedMachineNameRow
		if err := rows.Scan(&row.ID, &row.Name); err != nil {
			return nil, fmt.Errorf("scan owned active machine name: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owned active machine names: %w", err)
	}
	return out, nil
}

// ListInventoryChoicesForMachines returns inventory_choices with decided_at for the given machines.
func (r *MachineRepo) ListInventoryChoicesForMachines(ctx context.Context, machineIDs []int64) ([]ports.RepoApprovalInventoryChoiceRow, error) {
	if len(machineIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT machine_id, kind, key, state, decided_at
		FROM inventory_choices
		WHERE machine_id = ANY($1::bigint[])
		ORDER BY decided_at, id
	`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("list inventory choices for machines: %w", err)
	}
	defer rows.Close()

	var out []ports.RepoApprovalInventoryChoiceRow
	for rows.Next() {
		var row ports.RepoApprovalInventoryChoiceRow
		if err := rows.Scan(&row.MachineID, &row.Kind, &row.Key, &row.State, &row.DecidedAt); err != nil {
			return nil, fmt.Errorf("scan inventory choice for approval: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inventory choices for approval: %w", err)
	}
	return out, nil
}

// ListIgnoredReposForMachines returns ignored_repositories rows for the given machines.
func (r *MachineRepo) ListIgnoredReposForMachines(ctx context.Context, machineIDs []int64) ([]ports.MachineIgnoredRepoRow, error) {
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
		return nil, fmt.Errorf("list ignored repos for machines: %w", err)
	}
	defer rows.Close()

	var out []ports.MachineIgnoredRepoRow
	for rows.Next() {
		var row ports.MachineIgnoredRepoRow
		if err := rows.Scan(&row.MachineID, &row.Key); err != nil {
			return nil, fmt.Errorf("scan ignored repo for approval: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ignored repos for approval: %w", err)
	}
	return out, nil
}

// ListInstallationsCapsForMachines returns installation tool and capabilities rows for the given machines.
func (r *MachineRepo) ListInstallationsCapsForMachines(ctx context.Context, machineIDs []int64) ([]ports.MachineInstallationCapsRow, error) {
	if len(machineIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT machine_id, tool, capabilities, measured_at
		FROM installations
		WHERE machine_id = ANY($1::bigint[])
		ORDER BY tool ASC
	`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("list installations caps for machines: %w", err)
	}
	defer rows.Close()

	var out []ports.MachineInstallationCapsRow
	for rows.Next() {
		var row ports.MachineInstallationCapsRow
		if err := rows.Scan(&row.MachineID, &row.Tool, &row.Capabilities, &row.MeasuredAt); err != nil {
			return nil, fmt.Errorf("scan installation caps for approval: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installation caps for approval: %w", err)
	}
	return out, nil
}
