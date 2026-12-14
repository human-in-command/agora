package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.SessionSupportRepository = (*welcomeMockSessionRepo)(nil)
	_ ports.SessionSupportRepository = (*lot1aSessionRepo)(nil)
	_ ports.SessionSupportRepository = (*sessionRefStubRepo)(nil)
	_ ports.SessionSupportRepository = (*stubSessionRepo)(nil)
	_ ports.SessionSupportRepository = (*turnFailureSessions)(nil)
	_ ports.SessionSupportRepository = (*sessionCapsStubRepo)(nil)
	_ ports.SessionSupportRepository = (*sessionActivityStubRepo)(nil)
	_ ports.SessionSupportRepository = (*sessionUsageStubRepo)(nil)
	_ ports.SessionSupportRepository = (*sessionPulseStubRepo)(nil)
	_ ports.SessionSupportRepository = (*sessionUIListStubRepo)(nil)
)

// --- *welcomeMockSessionRepo ---

func (m *welcomeMockSessionRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (m *welcomeMockSessionRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (m *welcomeMockSessionRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *lot1aSessionRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *lot1aSessionRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *sessionRefStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *sessionRefStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *stubSessionRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *stubSessionRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *turnFailureSessions) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *turnFailureSessions) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *sessionCapsStubRepo ---

func (r *sessionCapsStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *sessionCapsStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *sessionCapsStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *sessionActivityStubRepo ---

func (r *sessionActivityStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *sessionActivityStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *sessionActivityStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *sessionUsageStubRepo ---

func (r *sessionUsageStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *sessionUsageStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *sessionUsageStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *sessionPulseStubRepo ---

func (r *sessionPulseStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *sessionPulseStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *sessionPulseStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *sessionPulseStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *sessionPulseStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *sessionPulseStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *sessionPulseStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *sessionPulseStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}

// --- *sessionUIListStubRepo ---

func (r *sessionUIListStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *sessionUIListStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *sessionUIListStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *sessionUIListStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *sessionUIListStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *sessionUIListStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *sessionUIListStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *sessionUIListStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}
