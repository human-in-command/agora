package httpapi

import (
	"log/slog"
	"time"
)

// Per-route thresholds for logRouteIfSlow.
const (
	// TEMPORARY (agora#94): for-you and /threads have medians of ~190-285 ms, so the default
	// 500 ms threshold would hide the breakdown of a typical call. Back to
	// slowStageThreshold once the diagnosis is done.
	forYouSlowThreshold  = 150 * time.Millisecond
	threadsSlowThreshold = 150 * time.Millisecond
)

// logRouteIfSlow is logIfSlow for routes that are not keyed by a thread, a batch or a
// window: one warn entry with every stage and its round trips when the request lasted
// longer than threshold.
func (t *stageTimer) logRouteIfSlow(logger *slog.Logger, route string, threshold time.Duration) {
	if t == nil || logger == nil {
		return
	}
	total := time.Since(t.start)
	if total < threshold {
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
