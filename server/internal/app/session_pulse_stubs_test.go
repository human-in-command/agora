package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.SessionPulseRepository = (*welcomeMockSessionRepo)(nil)
	_ ports.SessionPulseRepository = (*lot1aSessionRepo)(nil)
	_ ports.SessionPulseRepository = (*sessionRefStubRepo)(nil)
	_ ports.SessionPulseRepository = (*stubSessionRepo)(nil)
	_ ports.SessionPulseRepository = (*turnFailureSessions)(nil)
	_ ports.SessionPulseRepository = (*sessionCapsStubRepo)(nil)
	_ ports.SessionPulseRepository = (*sessionActivityStubRepo)(nil)
	_ ports.SessionPulseRepository = (*sessionUsageStubRepo)(nil)
)

// --- *welcomeMockSessionRepo ---

func (m *welcomeMockSessionRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *sessionCapsStubRepo ---

func (r *sessionCapsStubRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *sessionActivityStubRepo ---

func (r *sessionActivityStubRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}

// --- *sessionUsageStubRepo ---

func (r *sessionUsageStubRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	return nil, nil
}
func (r *sessionUsageStubRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	return nil, nil
}
