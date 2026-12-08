package httpapi

import (
	"context"
	"log/slog"
	"time"

	"agora/server/internal/domain"
)

type publicNameCacheKey struct{}

type publicNameHint struct{ agentID, sessionID int64 }

// publicNameCache memoizes public-name resolutions for the lifetime of one
// request, so a handler that resolves names in several places pays for each
// (agent, session hint) once. A request runs on one goroutine.
type publicNameCache struct {
	byKey map[publicNameHint]domain.PublicAgentName
	// known records the lookups that returned nothing, so they are not repeated.
	known map[publicNameHint]bool
}

// withPublicNameCache attaches an empty per-request cache to ctx.
func withPublicNameCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, publicNameCacheKey{}, &publicNameCache{
		byKey: map[publicNameHint]domain.PublicAgentName{},
		known: map[publicNameHint]bool{},
	})
}

func publicNameCacheFromContext(ctx context.Context) *publicNameCache {
	c, _ := ctx.Value(publicNameCacheKey{}).(*publicNameCache)
	return c
}

// resolveWithCache answers from the cache and asks resolve only for the missing
// agents, keeping the session hint of each agent as the caller gave it.
func (c *publicNameCache) resolveWithCache(
	agentIDs []int64,
	sessionByAgent map[int64]int64,
	resolve func(ids []int64, sessions map[int64]int64) map[int64]domain.PublicAgentName,
) map[int64]domain.PublicAgentName {
	out := make(map[int64]domain.PublicAgentName, len(agentIDs))
	var missing []int64
	var missingSessions map[int64]int64
	for _, id := range agentIDs {
		hint := publicNameHint{agentID: id, sessionID: sessionByAgent[id]}
		if !c.known[hint] {
			missing = append(missing, id)
			if sid, ok := sessionByAgent[id]; ok {
				if missingSessions == nil {
					missingSessions = make(map[int64]int64)
				}
				missingSessions[id] = sid
			}
			continue
		}
		if name, ok := c.byKey[hint]; ok {
			out[id] = name
		}
	}
	if len(missing) == 0 {
		return out
	}
	for id, name := range resolve(missing, missingSessions) {
		out[id] = name
	}
	for _, id := range missing {
		hint := publicNameHint{agentID: id, sessionID: sessionByAgent[id]}
		c.known[hint] = true
		if name, ok := out[id]; ok {
			c.byKey[hint] = name
		}
	}
	return out
}

// logWindowIfSlow is logIfSlow for routes keyed by a time window.
func (t *stageTimer) logWindowIfSlow(logger *slog.Logger, route string, windowHours int) {
	if t == nil || logger == nil {
		return
	}
	total := time.Since(t.start)
	if total < slowStageThreshold {
		return
	}
	attrs := []any{
		"route", route,
		"window_h", windowHours,
		"db_round_trips", t.counter.Count(),
		"total_ms", total.Milliseconds(),
	}
	slowest := stageRecord{}
	for _, s := range t.stages {
		attrs = append(attrs, "stage_"+s.name+"_ms", s.dur.Milliseconds(), "stage_"+s.name+"_queries", s.queries)
		if s.dur > slowest.dur {
			slowest = s
		}
	}
	attrs = append(attrs, "slowest_stage", slowest.name)
	logger.Warn("slow route", attrs...)
}
