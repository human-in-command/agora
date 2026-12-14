package app

import (
	"context"
	"log/slog"

	"agora/server/internal/domain"
)

// wakeHibernatedForOpenThread wakes any warm-hibernated handoffs attached to
// an open, non-archived thread after a message, thread creation, or invitation.
func (s *MessagingService) wakeHibernatedForOpenThread(
	ctx context.Context,
	thread domain.Thread,
	excludeSessionID *int64,
	trigger string,
	refID int64,
) {
	if s.hibernatedWaker == nil || thread.State != domain.ThreadStateOpen || thread.ArchivedAt != nil {
		return
	}
	if _, wakeErr := s.hibernatedWaker.WakeHibernatedHandoffsForThread(ctx, thread.ID, excludeSessionID); wakeErr != nil {
		logger := s.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("wake hibernated handoffs failed",
			slog.String("trigger", trigger),
			slog.Int64("thread_id", thread.ID),
			slog.Int64("ref_id", refID),
			slog.String("error", wakeErr.Error()),
		)
	}
}
