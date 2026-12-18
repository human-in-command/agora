package postgres

// The persistent facts of a session whose turn a usage limit cut, and the
// accounts a session's lineage was moved away from.

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/domain"
)

// ListLineageLeftAccounts lists the accounts the session, and the sessions it
// succeeds, were moved away from by an automatic credit switch since a moment.
func (r *WorkerRepo) ListLineageLeftAccounts(ctx context.Context, sessionID int64, since time.Time) ([]domain.LeftAccount, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH RECURSIVE chain AS (
		    SELECT h.session_id AS id, h.requested_at AS at
		    FROM handoffs h
		    WHERE h.successor_session_id = $1
		      AND h.parameters->>'credit_switch' = 'true'
		      AND h.requested_at > $2
		    UNION
		    SELECT h.session_id, h.requested_at
		    FROM handoffs h
		    JOIN chain c ON h.successor_session_id = c.id
		    WHERE h.parameters->>'credit_switch' = 'true'
		      AND h.requested_at > $2
		)
		SELECT s.tool_account_id, c.at
		FROM chain c
		JOIN sessions s ON s.id = c.id
		WHERE s.tool_account_id IS NOT NULL
	`, sessionID, since.UTC())
	if err != nil {
		return nil, fmt.Errorf("list lineage left accounts: %w", err)
	}
	defer rows.Close()
	var out []domain.LeftAccount
	for rows.Next() {
		var l domain.LeftAccount
		if err := rows.Scan(&l.AccountID, &l.LeftAt); err != nil {
			return nil, fmt.Errorf("scan lineage left account: %w", err)
		}
		l.LeftAt = l.LeftAt.UTC()
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetSessionTurnWait dates the wait of a session whose turn a limit cut.
func (r *WorkerRepo) SetSessionTurnWait(ctx context.Context, sessionID int64, until time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `UPDATE sessions SET turn_wait_until = $2 WHERE id = $1 AND ended_at IS NULL`, sessionID, until.UTC()); err != nil {
		return fmt.Errorf("set turn wait for session %d: %w", sessionID, err)
	}
	return nil
}

// ClearSessionTurnCut ends the cut: the session was woken, and a new failure
// would write a new one. The blockage text stays until a turn succeeds.
func (r *WorkerRepo) ClearSessionTurnCut(ctx context.Context, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `UPDATE sessions SET turn_failure_kind = NULL, turn_wait_until = NULL WHERE id = $1`, sessionID); err != nil {
		return fmt.Errorf("clear turn cut for session %d: %w", sessionID, err)
	}
	return nil
}
