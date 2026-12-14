package httpapi

import (
	"context"
	"log/slog"
)

// wakeHibernatedThread atomically wakes any hibernated handoffs participating
// in threadID after a human or guest posts a message, answers a question,
// uploads an attachment, or sends document review feedback.
func (rt *Router) wakeHibernatedThread(ctx context.Context, threadID int64) {
	if rt == nil || rt.deps.Orchestration == nil || threadID <= 0 {
		return
	}
	if _, err := rt.deps.Orchestration.WakeHibernatedHandoffsForThread(ctx, threadID, nil); err != nil {
		logger := rt.deps.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("wake hibernated handoffs after UI/content event failed",
			slog.Int64("thread_id", threadID),
			slog.String("error", err.Error()),
		)
	}
}
