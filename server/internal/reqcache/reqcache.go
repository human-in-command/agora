// Package reqcache holds per-request memoization shared between HTTP handlers and the
// PostgreSQL adapter, like dbtrace: handlers attach a cache to the context, the adapter
// uses it when present. It depends on nothing but the domain.
package reqcache

import (
	"context"

	"agora/server/internal/domain"
)

type projectIndexesKey struct{}

// OwnerIndex is one owner's project index and the repository each responder agent
// answers for.
type OwnerIndex struct {
	Index      *domain.ProjectIndex
	Responders map[int64]int64
}

// ProjectIndexes keeps the project indexes loaded for public-name resolution during one
// request. A request runs on one goroutine, and only read-only routes attach it.
type ProjectIndexes struct {
	byOwner map[int64]OwnerIndex
}

// WithProjectIndexes returns a context under which each owner's project index (four
// queries) is read at most once, however many times public names are resolved.
func WithProjectIndexes(ctx context.Context) context.Context {
	return context.WithValue(ctx, projectIndexesKey{}, &ProjectIndexes{byOwner: map[int64]OwnerIndex{}})
}

// ProjectIndexesFrom returns the cache attached to ctx, or nil.
func ProjectIndexesFrom(ctx context.Context) *ProjectIndexes {
	c, _ := ctx.Value(projectIndexesKey{}).(*ProjectIndexes)
	return c
}

// Get returns the cached index of an owner.
func (c *ProjectIndexes) Get(ownerID int64) (OwnerIndex, bool) {
	v, ok := c.byOwner[ownerID]
	return v, ok
}

// Put caches the index of an owner.
func (c *ProjectIndexes) Put(ownerID int64, v OwnerIndex) { c.byOwner[ownerID] = v }
