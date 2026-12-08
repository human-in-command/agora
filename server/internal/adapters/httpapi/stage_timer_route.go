package httpapi

import (
	"log/slog"
	"time"
)

// logRouteIfSlow is logIfSlow for routes that are not keyed by a thread, a batch or a
// window: one warn entry with every stage and its round trips above the threshold.
func (t *stageTimer) logRouteIfSlow(logger *slog.Logger, route string) {
	if t == nil || logger == nil {
		return
	}
	total := time.Since(t.start)
	if total < slowStageThreshold {
		return
	}
	attrs := []any{
		"route", route,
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
