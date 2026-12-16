package postgres

// MessagingRepo wakeups: creation, listing, withdrawal, claiming and
// thread-wide stop.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"sort"
	"time"
)

func (r *MessagingRepo) CreateWakeup(ctx context.Context, w domain.Wakeup) (domain.Wakeup, error) {
	q := QuerierFromContext(ctx, r.pool)

	// Lock the parent thread row inside the active transaction so per-thread
	// wakeup numbering is strictly monotonic without race conditions.
	var lockedID int64
	if err := q.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, w.ThreadID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Wakeup{}, domain.ErrNotFound
		}
		return domain.Wakeup{}, fmt.Errorf("lock thread %d for wakeup: %w", w.ThreadID, err)
	}

	var nextNumber int
	if err := q.QueryRow(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM wakeups WHERE thread_id = $1`, w.ThreadID).Scan(&nextNumber); err != nil {
		return domain.Wakeup{}, fmt.Errorf("next wakeup number in thread %d: %w", w.ThreadID, err)
	}

	var daysParam any
	if w.Days != "" {
		daysParam = w.Days
	}

	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO wakeups (
			thread_id, number, body, first_fire_at, interval_seconds, days,
			ends_at, next_fire_at, set_by_agent, set_by_session, set_at, state
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'active')
		RETURNING id
	`, w.ThreadID, nextNumber, w.Body, w.FirstFireAt, w.IntervalSeconds, daysParam,
		w.EndsAt, w.NextFireAt, w.SetByAgent, w.SetBySession, w.SetAt,
	).Scan(&id)
	if err != nil {
		return domain.Wakeup{}, fmt.Errorf("insert wakeup in thread %d: %w", w.ThreadID, err)
	}

	return scanWakeup(q.QueryRow(ctx, wakeupSelect+` WHERE wk.id = $1`, id))
}

func (r *MessagingRepo) ListWakeups(ctx context.Context, threadID int64, includeAll bool) ([]domain.Wakeup, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, wakeupSelect+`
		WHERE wk.thread_id = $1
		  AND ($2::boolean OR wk.state = 'active')
		ORDER BY wk.number ASC
	`, threadID, includeAll)
	if err != nil {
		return nil, fmt.Errorf("list wakeups in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.Wakeup, 0)
	for rows.Next() {
		item, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate wakeups: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) WithdrawWakeup(ctx context.Context, threadID int64, number int, reason string, at time.Time) (domain.Wakeup, error) {
	q := QuerierFromContext(ctx, r.pool)
	var reasonParam any
	if reason != "" {
		reasonParam = reason
	}
	var id int64
	err := q.QueryRow(ctx, `
		UPDATE wakeups
		SET state = 'withdrawn',
		    next_fire_at = NULL,
		    finished_at = $3,
		    end_reason = COALESCE($4, 'withdrawn')
		WHERE thread_id = $1 AND number = $2 AND state = 'active'
		RETURNING id
	`, threadID, number, at, reasonParam).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var existingState string
			checkErr := q.QueryRow(ctx, `SELECT state FROM wakeups WHERE thread_id = $1 AND number = $2`, threadID, number).Scan(&existingState)
			if errors.Is(checkErr, pgx.ErrNoRows) {
				return domain.Wakeup{}, domain.ErrNotFound
			}
			if checkErr != nil {
				return domain.Wakeup{}, fmt.Errorf("check wakeup (%d, %d): %w", threadID, number, checkErr)
			}
			return domain.Wakeup{}, domain.ErrConflict
		}
		return domain.Wakeup{}, fmt.Errorf("withdraw wakeup (%d, %d): %w", threadID, number, err)
	}
	return scanWakeup(q.QueryRow(ctx, wakeupSelect+` WHERE wk.id = $1`, id))
}

// ClaimDueWakeups locks and returns active wakeups due at or before now using
// FOR UPDATE SKIP LOCKED so multiple worker instances never fire the same
// reminder concurrently. Call inside TxManager.WithinTx.
func (r *MessagingRepo) ClaimDueWakeups(ctx context.Context, now time.Time, limit int) ([]domain.Wakeup, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, wakeupSelect+`
		WHERE wk.state = 'active'
		  AND wk.next_fire_at <= $1
		ORDER BY wk.next_fire_at ASC, wk.id ASC
		LIMIT $2
		FOR UPDATE OF wk SKIP LOCKED
	`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("claim due wakeups: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Wakeup, 0)
	for rows.Next() {
		item, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due wakeups: %w", err)
	}
	return out, nil
}

// StopActiveWakeupsForThread transitions all active wakeups on a thread to
// 'stopped' with the given end reason and returns their numbers in ascending
// order.
func (r *MessagingRepo) StopActiveWakeupsForThread(ctx context.Context, threadID int64, reason string, at time.Time) ([]int, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		UPDATE wakeups
		SET state = $2,
		    end_reason = $3,
		    next_fire_at = NULL,
		    finished_at = $4
		WHERE thread_id = $1
		  AND state = 'active'
		RETURNING number
	`, threadID, domain.WakeupStateStopped, reason, at)
	if err != nil {
		return nil, fmt.Errorf("stop active wakeups for thread %d: %w", threadID, err)
	}
	defer rows.Close()
	var numbers []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("scan stopped wakeup number: %w", err)
		}
		numbers = append(numbers, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stopped wakeup numbers: %w", err)
	}
	sort.Ints(numbers)
	return numbers, nil
}
