package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIAvailabilitiesReadRepository = (*fakeUIRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}

func (s *stubUIRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}

func (s *stubUIRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}

func (s *stubUIRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}

func (s *stubUIRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}

func (s *stubUIRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}

func (s *stubUIRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}
