package httpapi

import (
	"log/slog"
	"time"
)

// logBatchIfSlow is logIfSlow for connector batch routes: it reports the batch
// size instead of a thread and message count.
func (t *stageTimer) logBatchIfSlow(logger *slog.Logger, route string, machineID int64, batchSize int) {
	if t == nil || logger == nil {
		return
	}
	total := time.Since(t.start)
	if total < slowStageThreshold {
		return
	}
	attrs := []any{
		"route", route,
		"machine_id", machineID,
		"batch_size", batchSize,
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
