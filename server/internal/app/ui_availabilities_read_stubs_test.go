package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIAvailabilitiesReadRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIEraseRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIInvitationsRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIOrgAdminRepo)(nil)
	_ ports.UIAvailabilitiesReadRepository = (*stubUIOrgMembersRepo)(nil)
)

func (s *stubToolAccountUIRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubToolAccountUIRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubToolAccountUIRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubToolAccountUIRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubToolAccountUIRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubToolAccountUIRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubToolAccountUIRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubMachineActionsUIRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubMachineActionsUIRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubMachineActionsUIRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubMachineActionsUIRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubMachineActionsUIRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubMachineActionsUIRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubMachineActionsUIRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUIOperationsRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUIOperationsRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUIOperationsRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUIOperationsRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUIOperationsRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUIOperationsRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUIOperationsRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUIThreadSettingsRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUIThreadSettingsRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUIThreadSettingsRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUIThreadSettingsRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUILaunchRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUILaunchRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUILaunchRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUILaunchRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUILaunchRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUILaunchRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUILaunchRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUIEraseRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUIEraseRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUIEraseRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUIEraseRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUIEraseRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUIEraseRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUIEraseRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUIInvitationsRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUIInvitationsRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUIInvitationsRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUIInvitationsRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUIInvitationsRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUIInvitationsRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUIInvitationsRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUIOrgAdminRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUIOrgAdminRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUIOrgAdminRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUIOrgAdminRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUIOrgAdminRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUIOrgAdminRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUIOrgAdminRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}

func (s *stubUIOrgMembersRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, nil
}
func (s *stubUIOrgMembersRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (s *stubUIOrgMembersRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, nil
}
func (s *stubUIOrgMembersRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (s *stubUIOrgMembersRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (s *stubUIOrgMembersRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, nil
}
func (s *stubUIOrgMembersRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}
