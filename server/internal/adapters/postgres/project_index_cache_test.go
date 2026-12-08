package postgres_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/dbtrace"
	"agora/server/internal/reqcache"
	"agora/server/internal/testpg"
)

// TestPublicNamesProjectIndexCacheKeepsResultsAndBoundsQueries checks that resolving public
// names several times in one request under reqcache.WithProjectIndexes returns what separate
// uncached calls return, and that the project-index queries are not repeated.
func TestPublicNamesProjectIndexCacheKeepsResultsAndBoundsQueries(t *testing.T) {
	pool := testpg.NewDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	one := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
		return id
	}
	var agents []int64
	for _, login := range []string{"owner-a", "owner-b", "owner-c"} {
		user := one(`INSERT INTO users (login, display_name, email, state) VALUES ($1, $1, $1 || '@example.test', 'active') RETURNING id`, login)
		machine := one(`INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at) VALUES ($1, $2, 'machine', FALSE, FALSE, $3) RETURNING id`, login+"-box", user, now)
		agents = append(agents, one(`INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at) VALUES ($1, $2, 'claude', 'repo', $3, $3) RETURNING id`, machine, login+"-agent", now))
	}
	repo := postgres.NewMessagingRepo(pool)
	calls := [][]int64{{agents[0]}, {agents[1]}, {agents[0], agents[1], agents[2]}, {agents[2]}}

	run := func(c context.Context) (results []any, queries int64) {
		c, counter := dbtrace.WithCounter(c)
		for _, ids := range calls {
			results = append(results, repo.ResolvePublicAgentNames(c, ids, nil))
		}
		return results, counter.Count()
	}
	plain, plainQueries := run(ctx)
	cached, cachedQueries := run(reqcache.WithProjectIndexes(ctx))

	if !reflect.DeepEqual(plain, cached) {
		t.Fatalf("cached names differ\n plain:  %v\n cached: %v", plain, cached)
	}
	// Each owner's index (4 queries) is read once under the cache: 3 owners = 12 queries,
	// plus one agent lookup per call.
	if want := int64(len(calls)) + 3*4; cachedQueries > want {
		t.Fatalf("cached run issued %d queries, want at most %d (uncached: %d)", cachedQueries, want, plainQueries)
	}
	if cachedQueries >= plainQueries {
		t.Fatalf("cache saved nothing: %d cached vs %d plain queries", cachedQueries, plainQueries)
	}
}
