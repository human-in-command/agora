package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// evaluateLongReminder returns the too_long conduct reminder and whether the
// thread has at least one human participant. Agent-only threads never emit
// too_long reminders.
func (s *MessagingService) evaluateLongReminder(
	ctx context.Context,
	threadID int64,
	kind string,
	contentLen int,
	hasSummary bool,
) (*domain.ConductReminder, bool, error) {
	parts, err := s.repo.ListParticipants(ctx, threadID)
	if err != nil {
		return nil, false, err
	}
	hasHuman := false
	for _, p := range parts {
		if isHumanAgentType(p.AgentType) {
			hasHuman = true
			break
		}
	}
	if !hasHuman {
		return nil, false, nil
	}
	return domain.LongReminder(kind, contentLen, hasSummary, s.conduct.LongOver), true, nil
}

// createReactionBreadcrumb records the reaction notification breadcrumb for
// the message author's session so reactions continue to wake listeners.
func (s *MessagingService) createReactionBreadcrumb(
	ctx context.Context,
	threadID int64,
	msg domain.Message,
	fromAgentID int64,
	handle, emoji string,
	now time.Time,
) error {
	line := domain.ReactionNotificationLine(handle, emoji, msg.ID, msg.Content)
	_, err := s.repo.CreateBreadcrumb(ctx, domain.Breadcrumb{
		ToAgent:   *msg.AuthorAgent,
		ThreadID:  &threadID,
		Kind:      domain.BreadcrumbKindReaction,
		Line:      line,
		FromAgent: &fromAgentID,
		CreatedAt: now,
		ToSession: msg.AuthorSession,
	})
	return err
}
