package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.SessionCapabilitiesRepository = (*welcomeMockSessionRepo)(nil)
	_ ports.SessionCapabilitiesRepository = (*lot1aSessionRepo)(nil)
	_ ports.SessionCapabilitiesRepository = (*sessionRefStubRepo)(nil)
	_ ports.SessionCapabilitiesRepository = (*stubSessionRepo)(nil)
	_ ports.SessionCapabilitiesRepository = (*turnFailureSessions)(nil)
)

// --- *welcomeMockSessionRepo ---

func (m *welcomeMockSessionRepo) GetSessionCapabilitiesRow(context.Context, int64) (ports.SessionCapabilitiesRow, error) {
	return ports.SessionCapabilitiesRow{}, nil
}

func (m *welcomeMockSessionRepo) ResolveSessionToolAccount(context.Context, *int64, int64, string) (ports.SessionToolAccountSummary, bool, error) {
	return ports.SessionToolAccountSummary{}, false, nil
}

func (m *welcomeMockSessionRepo) ListInstallationDeclaredModelsRaw(context.Context, int64) ([]ports.InstallationDeclaredModelsRow, error) {
	return nil, nil
}

func (m *welcomeMockSessionRepo) ListToolAccountQuotas(context.Context, int64) ([]ports.SessionQuotaRow, error) {
	return nil, nil
}

func (m *welcomeMockSessionRepo) ListSessionLaunchedActions(context.Context, int64) ([]ports.SessionLaunchedActionRow, error) {
	return nil, nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) GetSessionCapabilitiesRow(context.Context, int64) (ports.SessionCapabilitiesRow, error) {
	return ports.SessionCapabilitiesRow{}, nil
}

func (r *lot1aSessionRepo) ResolveSessionToolAccount(context.Context, *int64, int64, string) (ports.SessionToolAccountSummary, bool, error) {
	return ports.SessionToolAccountSummary{}, false, nil
}

func (r *lot1aSessionRepo) ListInstallationDeclaredModelsRaw(context.Context, int64) ([]ports.InstallationDeclaredModelsRow, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListToolAccountQuotas(context.Context, int64) ([]ports.SessionQuotaRow, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListSessionLaunchedActions(context.Context, int64) ([]ports.SessionLaunchedActionRow, error) {
	return nil, nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) GetSessionCapabilitiesRow(context.Context, int64) (ports.SessionCapabilitiesRow, error) {
	return ports.SessionCapabilitiesRow{}, nil
}

func (r *sessionRefStubRepo) ResolveSessionToolAccount(context.Context, *int64, int64, string) (ports.SessionToolAccountSummary, bool, error) {
	return ports.SessionToolAccountSummary{}, false, nil
}

func (r *sessionRefStubRepo) ListInstallationDeclaredModelsRaw(context.Context, int64) ([]ports.InstallationDeclaredModelsRow, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListToolAccountQuotas(context.Context, int64) ([]ports.SessionQuotaRow, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListSessionLaunchedActions(context.Context, int64) ([]ports.SessionLaunchedActionRow, error) {
	return nil, nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) GetSessionCapabilitiesRow(context.Context, int64) (ports.SessionCapabilitiesRow, error) {
	return ports.SessionCapabilitiesRow{}, nil
}

func (r *stubSessionRepo) ResolveSessionToolAccount(context.Context, *int64, int64, string) (ports.SessionToolAccountSummary, bool, error) {
	return ports.SessionToolAccountSummary{}, false, nil
}

func (r *stubSessionRepo) ListInstallationDeclaredModelsRaw(context.Context, int64) ([]ports.InstallationDeclaredModelsRow, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListToolAccountQuotas(context.Context, int64) ([]ports.SessionQuotaRow, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListSessionLaunchedActions(context.Context, int64) ([]ports.SessionLaunchedActionRow, error) {
	return nil, nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) GetSessionCapabilitiesRow(context.Context, int64) (ports.SessionCapabilitiesRow, error) {
	return ports.SessionCapabilitiesRow{}, nil
}

func (r *turnFailureSessions) ResolveSessionToolAccount(context.Context, *int64, int64, string) (ports.SessionToolAccountSummary, bool, error) {
	return ports.SessionToolAccountSummary{}, false, nil
}

func (r *turnFailureSessions) ListInstallationDeclaredModelsRaw(context.Context, int64) ([]ports.InstallationDeclaredModelsRow, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListToolAccountQuotas(context.Context, int64) ([]ports.SessionQuotaRow, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListSessionLaunchedActions(context.Context, int64) ([]ports.SessionLaunchedActionRow, error) {
	return nil, nil
}
