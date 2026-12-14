package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/adapters/machinereturn"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.MachineActionsRepository = (*UIRepo)(nil)

func (r *UIRepo) GetOwnedMachine(ctx context.Context, machineID, ownerUserID int64) (domain.Machine, error) {
	var m domain.Machine
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, owner_user_id, name, is_operator, retired_at
		FROM machines
		WHERE id = $1 AND owner_user_id = $2
	`, machineID, ownerUserID).Scan(&m.ID, &m.OwnerUserID, &m.Name, &m.IsOperator, &m.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Machine{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Machine{}, fmt.Errorf("lookup machine %d: %w", machineID, err)
	}
	return m, nil
}

func revokeMachineTokensAndSessions(ctx context.Context, q Querier, machineID int64, now time.Time, revokedBy, reason string) (int64, error) {
	if _, err := q.Exec(ctx, `
		UPDATE machine_tokens
		SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, reason, machineID); err != nil {
		return 0, fmt.Errorf("revoke tokens for machine %d: %w", machineID, err)
	}
	sessTag, err := q.Exec(ctx, `
		UPDATE sessions
		SET ended_at = $1, end_reason = 'token_revoked'
		WHERE ended_at IS NULL
		  AND agent_id IN (SELECT id FROM agents WHERE machine_id = $2)
	`, now, machineID)
	if err != nil {
		return 0, fmt.Errorf("end sessions for machine %d: %w", machineID, err)
	}
	return sessTag.RowsAffected(), nil
}

func (r *UIRepo) RevokeMachine(ctx context.Context, machineID int64, now time.Time, revokedBy, reason string) (int64, error) {
	var sessionsEnded int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		n, err := revokeMachineTokensAndSessions(txCtx, r.q(txCtx), machineID, now, revokedBy, reason)
		if err != nil {
			return err
		}
		sessionsEnded = n
		return nil
	})
	return sessionsEnded, err
}

func (r *UIRepo) WithdrawMachine(ctx context.Context, machineID int64, now time.Time, revokedBy, reason string) (int64, error) {
	var sessionsEnded int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		if _, err := machinereturn.Lock(txCtx, q, machineID); err != nil {
			return err
		}
		if err := machinereturn.ClosePending(txCtx, q, machineID, now); err != nil {
			return err
		}
		n, err := revokeMachineTokensAndSessions(txCtx, q, machineID, now, revokedBy, reason)
		if err != nil {
			return err
		}
		if _, err := q.Exec(txCtx, `UPDATE machines SET retired_at = $1 WHERE id = $2`, now, machineID); err != nil {
			return fmt.Errorf("withdraw machine %d: %w", machineID, err)
		}
		sessionsEnded = n
		return nil
	})
	return sessionsEnded, err
}

func (r *UIRepo) MergeMachine(ctx context.Context, srcMachineID, dstMachineID int64, now time.Time, revokedBy, reason string) (int64, error) {
	var sessionsEnded int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		if _, err := machinereturn.Lock(txCtx, q, srcMachineID); err != nil {
			return err
		}
		if err := machinereturn.ClosePending(txCtx, q, srcMachineID, now); err != nil {
			return err
		}
		n, err := revokeMachineTokensAndSessions(txCtx, q, srcMachineID, now, revokedBy, reason)
		if err != nil {
			return err
		}
		if _, err := q.Exec(txCtx, `
			UPDATE machines
			SET merged_into_machine_id = $1, retired_at = COALESCE(retired_at, $2)
			WHERE id = $3
		`, dstMachineID, now, srcMachineID); err != nil {
			return fmt.Errorf("merge machine %d into %d: %w", srcMachineID, dstMachineID, err)
		}
		sessionsEnded = n
		return nil
	})
	return sessionsEnded, err
}

func (r *UIRepo) GetOwnedToolAccountKey(ctx context.Context, accountID, ownerUserID int64) (string, error) {
	var key string
	err := r.q(ctx).QueryRow(ctx, `
		SELECT key
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
	`, accountID, ownerUserID).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("load tool account key %d: %w", accountID, err)
	}
	return key, nil
}

func (r *UIRepo) UpsertInventoryChoice(ctx context.Context, machineID int64, kind, key, state string, decidedAt time.Time, decidedBy string) error {
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (machine_id, kind, key)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
	`, machineID, kind, key, state, decidedAt, decidedBy)
	if err != nil {
		return fmt.Errorf("upsert inventory choice: %w", err)
	}
	return nil
}

func (r *UIRepo) SetIgnoredRepository(ctx context.Context, machineID int64, key string, ignored bool, ignoredAt time.Time, ignoredBy string) error {
	if ignored {
		_, err := r.q(ctx).Exec(ctx, `
			INSERT INTO ignored_repositories (machine_id, key, ignored_at, ignored_by)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (machine_id, key) DO UPDATE SET ignored_at = EXCLUDED.ignored_at, ignored_by = EXCLUDED.ignored_by
		`, machineID, key, ignoredAt, ignoredBy)
		if err != nil {
			return fmt.Errorf("ignore repository: %w", err)
		}
		return nil
	}
	return r.deleteIgnoredRepositorySpellings(ctx, machineID, key)
}

// deleteIgnoredRepositorySpellings removes every spelling of the same folder
// (rows written before keys were canonical, e.g. `C:/Users/x` next to `c:\users\x`).
func (r *UIRepo) deleteIgnoredRepositorySpellings(ctx context.Context, machineID int64, key string) error {
	rows, err := r.q(ctx).Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return fmt.Errorf("list ignored repositories for machine %d: %w", machineID, err)
	}
	defer rows.Close()
	var victims []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return fmt.Errorf("scan ignored repository key: %w", err)
		}
		if k == key || domain.SameRepoPath(k, key) {
			victims = append(victims, k)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate ignored repositories for machine %d: %w", machineID, err)
	}
	if len(victims) == 0 {
		return nil
	}
	if _, err := r.q(ctx).Exec(ctx, `DELETE FROM ignored_repositories WHERE machine_id = $1 AND key = ANY($2::text[])`, machineID, victims); err != nil {
		return fmt.Errorf("delete ignored repositories for machine %d: %w", machineID, err)
	}
	return nil
}
