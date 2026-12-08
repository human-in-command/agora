// Package postgres provides PostgreSQL infrastructure adapters implementing
// Agora core ports: connection pool management, transactional execution
// (TxManager), Solo-profile LISTEN/NOTIFY EventBus, Solo-profile UNLOGGED
// EphemeralStore, and SQL migration helpers.
package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/dbtrace"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Querier is the common SQL execution surface satisfied by both *pgxpool.Pool
// and pgx.Tx (as well as sqlc DBTX).
type Querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PoolOption customizes a pgxpool.Config before connecting.
type PoolOption func(*pgxpool.Config)

// WithMaxConns sets the maximum number of connections in the pool.
func WithMaxConns(n int32) PoolOption {
	return func(cfg *pgxpool.Config) {
		if n > 0 {
			cfg.MaxConns = n
		}
	}
}

// WithMinConns sets the minimum number of idle connections kept in the pool.
func WithMinConns(n int32) PoolOption {
	return func(cfg *pgxpool.Config) {
		if n >= 0 {
			cfg.MinConns = n
		}
	}
}

// WithMaxConnLifetime sets the maximum lifetime of a pooled connection.
func WithMaxConnLifetime(d time.Duration) PoolOption {
	return func(cfg *pgxpool.Config) {
		if d > 0 {
			cfg.MaxConnLifetime = d
		}
	}
}

// WithMaxConnIdleTime sets the maximum idle time of a pooled connection.
func WithMaxConnIdleTime(d time.Duration) PoolOption {
	return func(cfg *pgxpool.Config) {
		if d > 0 {
			cfg.MaxConnIdleTime = d
		}
	}
}

// NewPool parses dsn, applies options, connects to PostgreSQL, and verifies
// connectivity with an initial Ping.
func NewPool(ctx context.Context, dsn string, opts ...PoolOption) (*pgxpool.Pool, error) {
	if dsn == "" {
		return nil, fmt.Errorf("postgres: empty DSN")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse DSN: %w", err)
	}
	// Ensure enough pooled connections for HTTP handlers, LISTEN/NOTIFY, and
	// concurrent background worker ticks (callers can still override via WithMaxConns).
	if cfg.MaxConns < 32 {
		cfg.MaxConns = 32
	}
	cfg.ConnConfig.Tracer = dbtrace.Tracer{}
	disableJITUnlessSet(cfg)
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: connect pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping pool: %w", err)
	}
	return pool, nil
}
