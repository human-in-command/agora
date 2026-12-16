package app

import (
	"context"
	"log/slog"

	"agora/server/internal/domain"
)

// wakeHibernatedForOpenThread wakes any warm-hibernated handoffs attached to
// an open, non-archived thread after a thread creation or an invitation.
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
		s.logWakeFailure(trigger, thread.ID, refID, wakeErr)
	}
}

// wakeHibernatedForMessage wakes the hibernated handoffs of a thread after a
// message. A human message wakes them all; an agent message wakes only the
// session it asks something (see domain.MessageWakesHibernatedSession). It
// returns the notice naming those an agent message left asleep.
func (s *MessagingService) wakeHibernatedForMessage(
	ctx context.Context,
	thread domain.Thread,
	excludeSessionID *int64,
	msg domain.Message,
	humanAuthor bool,
) string {
	if s.hibernatedWaker == nil || thread.State != domain.ThreadStateOpen || thread.ArchivedAt != nil {
		return ""
	}
	var replyParent *int64
	if msg.ReplyTo != nil && !msg.ReplyToDefaulted && !humanAuthor {
		if parent, err := s.repo.GetMessage(ctx, *msg.ReplyTo); err == nil && parent.AuthorSession != nil {
			replyParent = parent.AuthorSession
		}
	}
	_, asleep, wakeErr := s.hibernatedWaker.WakeHibernatedHandoffsForMessage(ctx, thread.ID, excludeSessionID, msg, replyParent, humanAuthor)
	if wakeErr != nil {
		s.logWakeFailure("message", thread.ID, msg.ID, wakeErr)
	}
	return domain.UnwokenNotice(asleep)
}

func (s *MessagingService) logWakeFailure(trigger string, threadID, refID int64, wakeErr error) {
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("wake hibernated handoffs failed",
		slog.String("trigger", trigger),
		slog.Int64("thread_id", threadID),
		slog.Int64("ref_id", refID),
		slog.String("error", wakeErr.Error()),
	)
}
