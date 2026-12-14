package app

import (
	"context"

	"agora/server/internal/domain"
)

// ClaimAgentNews returns the announcements the acting session has not received
// yet and marks them received: each one is returned once per session. Only the
// session itself receives them; nil for any other actor.
func (s *SessionService) ClaimAgentNews(ctx context.Context, actor domain.Actor) ([]domain.AgentNews, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return nil, nil
	}
	through, claimed, err := s.sessions.ClaimAgentNews(ctx, actor.SessionID, domain.LatestAgentNewsID())
	if err != nil || !claimed {
		return nil, err
	}
	return domain.AgentNewsAfter(domain.AgentNewsCatalog(), through), nil
}
