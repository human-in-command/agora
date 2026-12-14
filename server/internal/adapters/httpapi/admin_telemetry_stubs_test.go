package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var _ ports.AdminTelemetryRepository = (*fakeAuthRepo)(nil)

func (f *fakeAuthRepo) CreateAgentFeedback(context.Context, ports.CreateAgentFeedbackParams) (ports.AgentFeedbackRow, error) {
	return ports.AgentFeedbackRow{}, nil
}

func (f *fakeAuthRepo) ListAgentFeedback(context.Context, string, int) ([]ports.AgentFeedbackRow, error) {
	return nil, nil
}

func (f *fakeAuthRepo) UpdateAgentFeedback(context.Context, int64, *string, *string) (ports.AgentFeedbackRow, error) {
	return ports.AgentFeedbackRow{}, nil
}

func (f *fakeAuthRepo) GetHandoffsTelemetry(context.Context, int) (ports.AdminHandoffsTelemetryRow, error) {
	return ports.AdminHandoffsTelemetryRow{}, nil
}

func (f *fakeAuthRepo) GetArbitrationTelemetry(context.Context, int) (ports.AdminArbitrationTelemetryRow, error) {
	return ports.AdminArbitrationTelemetryRow{}, nil
}

func (f *fakeAuthRepo) GetFeedbackTelemetry(context.Context, int) (ports.AdminFeedbackTelemetryRow, error) {
	return ports.AdminFeedbackTelemetryRow{}, nil
}

func (f *fakeAuthRepo) GetTechnicalDBTelemetry(context.Context) (bool, int64) {
	return false, 0
}

func (f *fakeAuthRepo) GetAdminConsoleSystemStats(context.Context, time.Time) ports.AdminConsoleSystemStatsRow {
	return ports.AdminConsoleSystemStatsRow{}
}

func (f *fakeAuthRepo) ListAdminConsoleUsers(context.Context) ([]ports.AdminConsoleUserRow, error) {
	return nil, nil
}

func (f *fakeAuthRepo) ListAdminConsoleOrganizations(context.Context) ([]ports.AdminConsoleOrgRow, error) {
	return nil, nil
}

func (f *fakeAuthRepo) ListAdminConsoleMachines(context.Context, time.Time) ([]ports.AdminConsoleMachineRow, error) {
	return nil, nil
}
