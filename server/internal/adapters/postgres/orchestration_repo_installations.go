package postgres

// OrchestrationRepo installations: per-machine tool installations and their linked
// accounts.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
)

func (r *OrchestrationRepo) UpsertInstallation(ctx context.Context, inst domain.Installation) (domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	compat := strings.TrimSpace(inst.CompatStatus)
	if compat == "" {
		compat = domain.CompatStatusUnknown
	}
	var (
		out       domain.Installation
		ver       *string
		testedMin *string
		testedMax *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO installations (
			machine_id, tool, version, tool_account_id, capabilities,
			measured_at, tested_min_version, tested_max_version, compat_status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (machine_id, tool) DO UPDATE
		SET version = EXCLUDED.version,
		    tool_account_id = COALESCE(EXCLUDED.tool_account_id, installations.tool_account_id),
		    capabilities = COALESCE(EXCLUDED.capabilities, installations.capabilities),
		    measured_at = EXCLUDED.measured_at,
		    tested_min_version = EXCLUDED.tested_min_version,
		    tested_max_version = EXCLUDED.tested_max_version,
		    compat_status = EXCLUDED.compat_status
		RETURNING id, machine_id, tool, version, tool_account_id, capabilities,
		          measured_at, tested_min_version, tested_max_version, compat_status
	`, inst.MachineID, inst.Tool, nullableText(inst.Version), inst.ToolAccountID,
		nullableJSON(inst.Capabilities), inst.MeasuredAt,
		nullableText(inst.TestedMinVersion), nullableText(inst.TestedMaxVersion), compat).Scan(
		&out.ID, &out.MachineID, &out.Tool, &ver, &out.ToolAccountID,
		&out.Capabilities, &out.MeasuredAt, &testedMin, &testedMax, &out.CompatStatus,
	)
	if err != nil {
		return domain.Installation{}, fmt.Errorf("upsert installation %q on machine %d: %w", inst.Tool, inst.MachineID, err)
	}
	if ver != nil {
		out.Version = *ver
	}
	if testedMin != nil {
		out.TestedMinVersion = *testedMin
	}
	if testedMax != nil {
		out.TestedMaxVersion = *testedMax
	}
	out.MachineName = inst.MachineName
	return out, nil
}

func (r *OrchestrationRepo) ListInstallationsByMachine(ctx context.Context, machineID int64) ([]domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, i.version, i.tool_account_id,
		       i.capabilities, i.measured_at, i.tested_min_version,
		       i.tested_max_version, i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE m.owner_user_id = (SELECT owner_user_id FROM machines WHERE id = $1)
		  AND (m.retired_at IS NULL OR m.id = $1)
		ORDER BY i.tool ASC, i.id ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list installations for machine %d: %w", machineID, err)
	}
	defer rows.Close()
	all, err := scanInstallations(rows)
	if err != nil {
		return nil, err
	}
	// The owner's other machines are read for the models of the subscriptions they share.
	out := make([]domain.Installation, 0, len(all))
	for _, inst := range domain.ShareSubscriptionModels(all) {
		if inst.MachineID == machineID {
			out = append(out, inst)
		}
	}
	if err := r.hydrateInstallationAccounts(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *OrchestrationRepo) ListInstallationsByOwner(ctx context.Context, ownerUserID int64) ([]domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, i.version, i.tool_account_id,
		       i.capabilities, i.measured_at, i.tested_min_version,
		       i.tested_max_version, i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY m.name ASC, i.tool ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list installations for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()
	all, err := scanInstallations(rows)
	if err != nil {
		return nil, err
	}
	shared := domain.ShareSubscriptionModels(all)
	if err := r.hydrateInstallationAccounts(ctx, shared); err != nil {
		return nil, err
	}
	return shared, nil
}

func (r *OrchestrationRepo) hydrateInstallationAccounts(ctx context.Context, insts []domain.Installation) error {
	if len(insts) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(insts))
	for _, inst := range insts {
		ids = append(ids, inst.ID)
	}
	byInst, err := r.ListInstallationAccountsByInstallationIDs(ctx, ids)
	if err != nil {
		return err
	}
	for i := range insts {
		if accs := byInst[insts[i].ID]; len(accs) > 0 {
			insts[i].Accounts = accs
		}
	}
	return nil
}

func (r *OrchestrationRepo) UpsertInstallationAccount(ctx context.Context, ia domain.InstallationAccount) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO installation_accounts (
			installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (installation_id, tool_account_id) DO UPDATE
		SET models = COALESCE(EXCLUDED.models, installation_accounts.models),
		    max_slots = COALESCE(EXCLUDED.max_slots, installation_accounts.max_slots),
		    available_slots = COALESCE(EXCLUDED.available_slots, installation_accounts.available_slots),
		    available = COALESCE(EXCLUDED.available, installation_accounts.available),
		    status = COALESCE(EXCLUDED.status, installation_accounts.status),
		    warm = COALESCE(EXCLUDED.warm, installation_accounts.warm),
		    measured_at = COALESCE(EXCLUDED.measured_at, installation_accounts.measured_at)
	`, ia.InstallationID, ia.ToolAccountID, nullableJSON(ia.Models), ia.MaxSlots, ia.AvailableSlots, ia.Available, nullableText(ia.Status), ia.Warm, ia.MeasuredAt)
	if err != nil {
		return fmt.Errorf("upsert installation account (%d, %d): %w", ia.InstallationID, ia.ToolAccountID, err)
	}
	return nil
}

func (r *OrchestrationRepo) SyncInstallationAccounts(ctx context.Context, installationID int64, accounts []domain.InstallationAccount) error {
	q := QuerierFromContext(ctx, r.pool)
	keepIDs := make([]int64, 0, len(accounts))
	for _, ia := range accounts {
		ia.InstallationID = installationID
		if _, err := q.Exec(ctx, `
			INSERT INTO installation_accounts (
				installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (installation_id, tool_account_id) DO UPDATE
			SET models = COALESCE(EXCLUDED.models, installation_accounts.models),
			    max_slots = EXCLUDED.max_slots,
			    available_slots = EXCLUDED.available_slots,
			    available = EXCLUDED.available,
			    status = EXCLUDED.status,
			    warm = EXCLUDED.warm,
			    measured_at = EXCLUDED.measured_at
		`, ia.InstallationID, ia.ToolAccountID, nullableJSON(ia.Models), ia.MaxSlots, ia.AvailableSlots, ia.Available, nullableText(ia.Status), ia.Warm, ia.MeasuredAt); err != nil {
			return fmt.Errorf("sync installation account (%d, %d): %w", ia.InstallationID, ia.ToolAccountID, err)
		}
		keepIDs = append(keepIDs, ia.ToolAccountID)
	}
	if len(keepIDs) > 0 {
		if _, err := q.Exec(ctx, `
			DELETE FROM installation_accounts
			WHERE installation_id = $1 AND NOT (tool_account_id = ANY($2::bigint[]))
		`, installationID, keepIDs); err != nil {
			return fmt.Errorf("prune installation accounts for installation %d: %w", installationID, err)
		}
	}
	return nil
}

func (r *OrchestrationRepo) ListInstallationAccountsByInstallationIDs(ctx context.Context, installationIDs []int64) (map[int64][]domain.InstallationAccount, error) {
	out := make(map[int64][]domain.InstallationAccount)
	if len(installationIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
		FROM installation_accounts
		WHERE installation_id = ANY($1::bigint[])
		ORDER BY installation_id ASC, tool_account_id ASC
	`, installationIDs)
	if err != nil {
		return nil, fmt.Errorf("list installation accounts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			ia     domain.InstallationAccount
			status *string
		)
		if err := rows.Scan(
			&ia.InstallationID, &ia.ToolAccountID, &ia.Models,
			&ia.MaxSlots, &ia.AvailableSlots, &ia.Available, &status, &ia.Warm, &ia.MeasuredAt,
		); err != nil {
			return nil, fmt.Errorf("scan installation account: %w", err)
		}
		if status != nil {
			ia.Status = *status
		}
		out[ia.InstallationID] = append(out[ia.InstallationID], ia)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installation accounts: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) FindInstallationByMachineAndTool(ctx context.Context, machineID int64, tool string) (domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out       domain.Installation
		ver       *string
		testedMin *string
		testedMax *string
	)
	err := q.QueryRow(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, i.version, i.tool_account_id,
		       i.capabilities, i.measured_at, i.tested_min_version,
		       i.tested_max_version, i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE i.machine_id = $1 AND lower(i.tool) = lower($2)
		LIMIT 1
	`, machineID, tool).Scan(
		&out.ID, &out.MachineID, &out.MachineName, &out.Tool, &ver, &out.ToolAccountID,
		&out.Capabilities, &out.MeasuredAt, &testedMin, &testedMax, &out.CompatStatus,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Installation{}, domain.ErrNotFound
		}
		return domain.Installation{}, fmt.Errorf("find installation %q on machine %d: %w", tool, machineID, err)
	}
	if ver != nil {
		out.Version = *ver
	}
	if testedMin != nil {
		out.TestedMinVersion = *testedMin
	}
	if testedMax != nil {
		out.TestedMaxVersion = *testedMax
	}
	if accs, iaErr := r.ListInstallationAccountsByInstallationIDs(ctx, []int64{out.ID}); iaErr == nil && len(accs[out.ID]) > 0 {
		out.Accounts = accs[out.ID]
	}
	return out, nil
}

func scanInstallations(rows pgx.Rows) ([]domain.Installation, error) {
	out := make([]domain.Installation, 0)
	for rows.Next() {
		var (
			inst      domain.Installation
			ver       *string
			testedMin *string
			testedMax *string
		)
		if err := rows.Scan(
			&inst.ID, &inst.MachineID, &inst.MachineName, &inst.Tool, &ver, &inst.ToolAccountID,
			&inst.Capabilities, &inst.MeasuredAt, &testedMin, &testedMax, &inst.CompatStatus,
		); err != nil {
			return nil, fmt.Errorf("scan installation: %w", err)
		}
		if ver != nil {
			inst.Version = *ver
		}
		if testedMin != nil {
			inst.TestedMinVersion = *testedMin
		}
		if testedMax != nil {
			inst.TestedMaxVersion = *testedMax
		}
		out = append(out, inst)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installations: %w", err)
	}
	return out, nil
}
