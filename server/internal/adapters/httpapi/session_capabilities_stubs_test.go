package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var _ ports.SessionCapabilitiesRepository = (*f1StubSessionRepo)(nil)

func (r *f1StubSessionRepo) GetSessionCapabilitiesRow(context.Context, int64) (ports.SessionCapabilitiesRow, error) {
	return ports.SessionCapabilitiesRow{}, nil
}

func (r *f1StubSessionRepo) ResolveSessionToolAccount(context.Context, *int64, int64, string) (ports.SessionToolAccountSummary, bool, error) {
	return ports.SessionToolAccountSummary{}, false, nil
}

func (r *f1StubSessionRepo) ListInstallationDeclaredModelsRaw(context.Context, int64) ([]ports.InstallationDeclaredModelsRow, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) ListToolAccountQuotas(context.Context, int64) ([]ports.SessionQuotaRow, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) ListSessionLaunchedActions(context.Context, int64) ([]ports.SessionLaunchedActionRow, error) {
	return nil, nil
}
