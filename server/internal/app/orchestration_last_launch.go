package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// lastLaunchByProvider reads the date of the last launch on each provider, for
// free subscriptions without a reading to take turns (#970). A repository
// without the read, or a failed one, keeps the order the turns would give with
// no launches recorded.
func (s *OrchestrationService) lastLaunchByProvider(ctx context.Context, ownerUserID int64) map[string]time.Time {
	reader, ok := s.repo.(interface {
		ListProviderLastLaunches(ctx context.Context, ownerUserID int64) ([]domain.ProviderLastLaunch, error)
	})
	if !ok {
		return nil
	}
	launches, err := reader.ListProviderLastLaunches(ctx, ownerUserID)
	if err != nil {
		return nil
	}
	return domain.LastLaunchByProvider(launches)
}
