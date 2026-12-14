package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.SessionActivityRepository = (*welcomeMockSessionRepo)(nil)
	_ ports.SessionActivityRepository = (*lot1aSessionRepo)(nil)
	_ ports.SessionActivityRepository = (*sessionRefStubRepo)(nil)
	_ ports.SessionActivityRepository = (*stubSessionRepo)(nil)
	_ ports.SessionActivityRepository = (*turnFailureSessions)(nil)
	_ ports.SessionActivityRepository = (*sessionCapsStubRepo)(nil)
)

// --- *welcomeMockSessionRepo ---

func (m *welcomeMockSessionRepo) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	return nil, nil
}

func (m *welcomeMockSessionRepo) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (m *welcomeMockSessionRepo) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	return nil, nil
}

func (m *welcomeMockSessionRepo) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	return nil, nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	return nil, nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	return nil, nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (r *stubSessionRepo) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	return nil, nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (r *turnFailureSessions) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	return nil, nil
}

// --- *sessionCapsStubRepo ---

func (r *sessionCapsStubRepo) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	return nil, nil
}

func (r *sessionCapsStubRepo) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	return nil, nil
}

func (r *sessionCapsStubRepo) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	return nil, nil
}

func (r *sessionCapsStubRepo) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	return nil, nil
}
