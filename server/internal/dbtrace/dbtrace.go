// Package dbtrace counts PostgreSQL round-trips per request so slow-route logs
// can say how many queries a handler issued. It has no dependency on the
// adapters: the pool installs Tracer, handlers attach a counter to the context.
package dbtrace

import (
	"context"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
)

type ctxKey struct{}

// Counter counts the queries started under a context carrying it.
type Counter struct{ n atomic.Int64 }

// Count returns the number of queries started so far.
func (c *Counter) Count() int64 {
	if c == nil {
		return 0
	}
	return c.n.Load()
}

// WithCounter returns a context that counts every query run under it.
func WithCounter(ctx context.Context) (context.Context, *Counter) {
	c := &Counter{}
	return context.WithValue(ctx, ctxKey{}, c), c
}

// Tracer is a pgx.QueryTracer that feeds the Counter found in the context.
type Tracer struct{}

// TraceQueryStart increments the context's counter, if any.
func (Tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	if c, ok := ctx.Value(ctxKey{}).(*Counter); ok {
		c.n.Add(1)
	}
	return ctx
}

// TraceQueryEnd is a no-op.
func (Tracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
