package ports

import "context"

// TxOptions configures isolation and access mode for a transaction.
type TxOptions struct {
	ReadOnly bool
}

// TxManager executes fn inside a database transaction.
//
// Implementations attach the active transaction handle to the context passed
// to fn. Repository methods read that handle from ctx when present, or use the
// connection pool otherwise. Nested calls to WithinTx reuse the outer
// transaction (or a savepoint when required).
//
// If fn returns a non-nil error or panics, the transaction is rolled back.
// Domain events must be published after WithinTx returns nil, never inside fn.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
	WithinTxOptions(ctx context.Context, opts TxOptions, fn func(ctx context.Context) error) error
}
