package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var _ ports.SessionSupportRepository = (*f1StubSessionRepo)(nil)

func (r *f1StubSessionRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	return 0, nil
}
func (r *f1StubSessionRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	return ports.ServedWelcomeRow{}, nil
}
func (r *f1StubSessionRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	return "", nil
}
