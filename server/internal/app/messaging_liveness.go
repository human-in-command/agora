package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// SetEphemeralStore attaches the volatile presence store used to enrich session liveness.
func (s *MessagingService) SetEphemeralStore(e ports.EphemeralStore) {
	s.ephemeral = e
}

// sessionLiveness loads durable session liveness from Postgres and overlays volatile
// WaitingUntil / LastPulseAt from EphemeralStore so Cluster (Valkey) never reads stale SQL.
func (s *MessagingService) sessionLiveness(ctx context.Context, sessionID int64) (domain.SessionLiveness, error) {
	live, err := s.repo.GetSessionLiveness(ctx, sessionID)
	if err != nil || s.ephemeral == nil {
		return live, err
	}
	pres, pErr := s.ephemeral.GetPresence(ctx, sessionID)
	if pErr == nil && pres != nil {
		live.WaitingUntil = pres.WaitingUntil
		live.LastPulseAt = pres.LastPulseAt
	}
	return live, nil
}
