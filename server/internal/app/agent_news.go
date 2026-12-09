package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ClaimAgentNews returns the announcements the acting session has not received
// yet and marks them received: each one is returned once per session. Only the
// session itself receives them; nil for any other actor.
func (s *SessionService) ClaimAgentNews(ctx context.Context, actor domain.Actor) ([]domain.AgentNews, error) {
	repo, ok := s.sessions.(ports.AgentNewsRepository)
	if !ok || actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return nil, nil
	}
	through, claimed, err := repo.ClaimAgentNews(ctx, actor.SessionID, domain.LatestAgentNewsID())
	if err != nil || !claimed {
		return nil, err
	}
	return domain.AgentNewsAfter(domain.AgentNewsCatalog(), through), nil
}
