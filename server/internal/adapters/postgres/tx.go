package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/ports"
)

const rollbackTimeout = 5 * time.Second

type txContextKey struct{}

type txState struct {
	tx       pgx.Tx
	readOnly bool
}

// TxFromContext returns the active pgx.Tx attached to ctx by TxManager, if any.
func TxFromContext(ctx context.Context) (pgx.Tx, bool) {
	if ctx == nil {
		return nil, false
	}
	st, ok := ctx.Value(txContextKey{}).(txState)
	if !ok || st.tx == nil {
		return nil, false
	}
	return st.tx, true
}

// QuerierFromContext returns the active pgx.Tx from ctx when inside a
// transaction, or falls back to pool for standalone queries.
func QuerierFromContext(ctx context.Context, pool *pgxpool.Pool) Querier {
	if tx, ok := TxFromContext(ctx); ok {
		return tx
	}
	if pool == nil {
		return nil
	}
	return pool
}

// TxManager implements ports.TxManager backed by a pgxpool.Pool.
type TxManager struct {
	pool *pgxpool.Pool
}

// Compile-time check that *TxManager implements ports.TxManager.
var _ ports.TxManager = (*TxManager)(nil)

// NewTxManager creates a TxManager bound to pool.
func NewTxManager(pool *pgxpool.Pool) *TxManager {
	return &TxManager{pool: pool}
}

// WithinTx executes fn inside a read-write PostgreSQL transaction.
func (m *TxManager) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return m.WithinTxOptions(ctx, ports.TxOptions{}, fn)
}

// WithinTxOptions executes fn inside a PostgreSQL transaction configured by
// opts. When ctx already carries an active transaction, a PostgreSQL savepoint
// is opened via outerTx.Begin so nested failures roll back cleanly without
// corrupting the outer transaction.
func (m *TxManager) WithinTxOptions(ctx context.Context, opts ports.TxOptions, fn func(ctx context.Context) error) error {
	if m == nil || m.pool == nil {
		return fmt.Errorf("postgres: tx manager has nil pool")
	}
	if fn == nil {
		return fmt.Errorf("postgres: tx callback is nil")
	}

	var (
		tx       pgx.Tx
		readOnly = opts.ReadOnly
		err      error
	)

	if outer, ok := ctx.Value(txContextKey{}).(txState); ok && outer.tx != nil {
		if outer.readOnly && !opts.ReadOnly {
			return fmt.Errorf("postgres: cannot start read-write transaction inside read-only transaction")
		}
		readOnly = outer.readOnly || opts.ReadOnly
		tx, err = outer.tx.Begin(ctx)
		if err != nil {
			return fmt.Errorf("postgres: begin nested savepoint: %w", err)
		}
	} else {
		pgxOpts := pgx.TxOptions{AccessMode: pgx.ReadWrite}
		if opts.ReadOnly {
			pgxOpts.AccessMode = pgx.ReadOnly
		}
		tx, err = m.pool.BeginTx(ctx, pgxOpts)
		if err != nil {
			return fmt.Errorf("postgres: begin transaction: %w", err)
		}
	}

	txCtx := context.WithValue(ctx, txContextKey{}, txState{tx: tx, readOnly: readOnly})

	committed := false
	defer func() {
		if committed {
			return
		}
		// Roll back using a detached context with a bounded timeout so a
		// cancelled caller context does not leave the transaction open.
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx) // best-effort rollback on error or panic
	}()

	if err := fn(txCtx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		if errors.Is(err, pgx.ErrTxCommitRollback) {
			return fmt.Errorf("postgres: commit rolled back: %w", err)
		}
		return fmt.Errorf("postgres: commit transaction: %w", err)
	}
	committed = true
	return nil
}
