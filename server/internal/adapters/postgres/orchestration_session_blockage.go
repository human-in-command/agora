package postgres

// Session blockage states: the turn failure state and the delivery heartbeat
// states, with the author rule between them (delivery clears only its own,
// a successful turn clears only turn).

import (
	"agora/server/internal/domain"
	"context"
	"fmt"
	"strings"
	"time"
)

// SetTurnFailureBlockage: a failed turn sets the state with author 'turn'.
func (r *OrchestrationRepo) SetTurnFailureBlockage(ctx context.Context, sessionID int64, cause string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := domain.TruncateRunes(strings.TrimSpace(cause), 200)
	if trimmed == "" {
		return nil
	}
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET delivery_blocked = $2,
		    delivery_blocked_at = $3,
		    delivery_blocked_author = 'turn'
		WHERE id = $1 AND ended_at IS NULL
	`, sessionID, trimmed, now)
	if err != nil {
		return fmt.Errorf("set turn failure blockage for session %d: %w", sessionID, err)
	}
	return nil
}

// ClearTurnBlockage: a successful turn clears only a 'turn' state; clearing
// nothing (no state, or a 'delivery' state) is a no-op.
func (r *OrchestrationRepo) ClearTurnBlockage(ctx context.Context, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET delivery_blocked = NULL,
		    delivery_blocked_at = NULL,
		    delivery_blocked_author = NULL
		WHERE id = $1 AND delivery_blocked_author = 'turn'
	`, sessionID)
	if err != nil {
		return fmt.Errorf("clear turn blockage for session %d: %w", sessionID, err)
	}
	return nil
}

// UpdateDeliveryBlockageOnly updates delivery_blocked/delivery_blocked_at without
// refreshing last_seen_at or session_deliverers.heartbeat_at (used when listening=false).
// UpdateDeliveryBlockageOnly updates delivery_blocked/delivery_blocked_at without
// refreshing last_seen_at or session_deliverers.heartbeat_at (used when
// listening=false). Same author rule as the heartbeat: it writes only with
// author 'delivery' and never overwrites or clears a 'turn' state.
func (r *OrchestrationRepo) UpdateDeliveryBlockageOnly(ctx context.Context, sessionID int64, blocked string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := strings.TrimSpace(blocked)
	var query string
	var args []any
	if trimmed != "" {
		trimmed = domain.TruncateRunes(trimmed, 200)
		query = `UPDATE sessions
		         SET delivery_blocked = $2,
		             delivery_blocked_at = $3,
		             delivery_blocked_author = 'delivery'
		         WHERE id = $1
		           AND (delivery_blocked_author IS NULL OR delivery_blocked_author <> 'turn')`
		args = []any{sessionID, trimmed, now}
	} else {
		query = `UPDATE sessions
		         SET delivery_blocked = NULL,
		             delivery_blocked_at = NULL,
		             delivery_blocked_author = NULL
		         WHERE id = $1
		           AND (delivery_blocked_author IS NULL OR delivery_blocked_author = 'delivery')`
		args = []any{sessionID}
	}
	if _, err := q.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("update delivery blockage only for session %d: %w", sessionID, err)
	}
	return nil
}
