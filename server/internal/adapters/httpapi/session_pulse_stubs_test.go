package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var _ ports.SessionPulseRepository = (*f1StubSessionRepo)(nil)

func (r *f1StubSessionRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}
