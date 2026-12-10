// Package machinereturn holds the SQL of a machine that leaves and of one that
// comes back, shared by every path that does either. Each function runs inside
// the transaction of its caller.
package machinereturn

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"agora/server/internal/domain"
)

// Tx is the part of a transaction used here.
type Tx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Lock locks the machine until the end of the transaction and reads what decides
// its return. Every path locks the machine before its tokens.
func Lock(ctx context.Context, tx Tx, machineID int64) (domain.MachineReturn, error) {
	var (
		m    domain.MachineReturn
		into *string
	)
	err := tx.QueryRow(ctx, `
		SELECT m.name, m.retired_at, target.name
		FROM machines m
		LEFT JOIN machines target ON target.id = m.merged_into_machine_id
		WHERE m.id = $1
		FOR UPDATE OF m
	`, machineID).Scan(&m.Name, &m.RetiredAt, &into)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, domain.ErrNotFound
	}
	if err != nil {
		return m, fmt.Errorf("lock machine %d: %w", machineID, err)
	}
	if into != nil {
		m.MergedInto = *into
	}
	return m, nil
}

// ClosePending ends what still awaits the machine: the installation codes and the
// approved enrollments that name it, the orders not yet taken by its connector.
// The machine is locked first.
func ClosePending(ctx context.Context, tx Tx, machineID int64, now time.Time) error {
	for _, s := range []struct{ what, sql string }{
		// A code being exchanged is skipped: it waits for the lock on the machine.
		{"installation codes", `
			UPDATE installation_codes SET expires_at = LEAST(expires_at, $2)
			WHERE id IN (
				SELECT id FROM installation_codes
				WHERE machine_id = $1 AND used_at IS NULL
				FOR UPDATE SKIP LOCKED
			)`},
		{"enrollments", `
			UPDATE enrollments e SET state = 'expired', expires_at = LEAST(e.expires_at, $2)
			FROM machines m
			WHERE m.id = $1 AND e.owner_user_id = m.owner_user_id
			  AND e.machine_name = m.name AND e.state = 'approved'`},
		{"orders", `
			UPDATE actions a
			SET state = 'cancelled', finished_at = $2,
			    result = COALESCE(a.result, '{}'::jsonb) || jsonb_build_object('reason', 'machine_retired')
			WHERE a.state = 'requested'
			  AND a.type IN (
			      'agora/host.session.spawn', 'launch', 'spawn',
			      'agora/session.terminate', 'terminate',
			      'agora/session.effort.set', 'effort',
			      'agora/host.fs.browse', 'browse'
			  )
			  AND (
			      EXISTS (SELECT 1 FROM installations i WHERE i.id = a.target_installation_id AND i.machine_id = $1)
			      OR EXISTS (SELECT 1 FROM sessions s JOIN agents ag ON ag.id = s.agent_id
			                 WHERE s.id = a.target_session_id AND ag.machine_id = $1)
			      OR a.parameters->>'machine_id' = ($1::bigint)::text
			  )`},
		{"tool reconnections", `
			UPDATE reconnect_streams
			SET step = 'cancelled', code = NULL, finished_at = $2, updated_at = $2
			WHERE machine_id = $1 AND finished_at IS NULL`},
	} {
		if _, err := tx.Exec(ctx, s.sql, machineID, now); err != nil {
			return fmt.Errorf("close pending %s of machine %d: %w", s.what, machineID, err)
		}
	}
	return nil
}

// BringBack makes a retired machine active again: its name, settings and history
// are its own still, its former tokens stay revoked. The caller has locked and
// checked it, and issues its new token.
func BringBack(ctx context.Context, tx Tx, machineID int64, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE machine_tokens SET revoked_at = $2, revoked_by = 'agora', revoked_reason = 'machine retired'
		WHERE machine_id = $1 AND revoked_at IS NULL
	`, machineID, now); err != nil {
		return fmt.Errorf("revoke tokens of machine %d: %w", machineID, err)
	}
	if err := ClosePending(ctx, tx, machineID, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE machines SET retired_at = NULL WHERE id = $1`, machineID); err != nil {
		return fmt.Errorf("bring machine %d back: %w", machineID, err)
	}
	return nil
}
