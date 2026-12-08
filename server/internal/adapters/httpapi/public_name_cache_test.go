package httpapi

import (
	"context"
	"testing"

	"agora/server/internal/domain"
)

func TestPublicNameCacheResolvesEachAgentSessionPairOnce(t *testing.T) {
	ctx := withPublicNameCache(context.Background())
	cache := publicNameCacheFromContext(ctx)
	var calls [][]int64
	resolve := func(ids []int64, _ map[int64]int64) map[int64]domain.PublicAgentName {
		calls = append(calls, append([]int64(nil), ids...))
		out := map[int64]domain.PublicAgentName{}
		for _, id := range ids {
			if id != 3 { // agent 3 has no public name
				out[id] = domain.PublicAgentName{}
			}
		}
		return out
	}

	first := cache.resolveWithCache([]int64{1, 2, 3}, nil, resolve)
	if len(first) != 2 || len(calls) != 1 {
		t.Fatalf("first: %d names, %d calls", len(first), len(calls))
	}
	// Same agents again (including the unnamed one): no query.
	second := cache.resolveWithCache([]int64{1, 2, 3}, nil, resolve)
	if len(second) != 2 || len(calls) != 1 {
		t.Fatalf("second: %d names, %d calls", len(second), len(calls))
	}
	// A new agent only asks for itself.
	cache.resolveWithCache([]int64{2, 4}, nil, resolve)
	if len(calls) != 2 || len(calls[1]) != 1 || calls[1][0] != 4 {
		t.Fatalf("third call asked for %v", calls)
	}
	// Same agent with a different session hint is a different lookup.
	cache.resolveWithCache([]int64{1}, map[int64]int64{1: 77}, resolve)
	if len(calls) != 3 {
		t.Fatalf("session-hinted lookup was served from the hint-less cache: %v", calls)
	}
}
