package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.SessionUsageRepository = (*welcomeMockSessionRepo)(nil)
	_ ports.SessionUsageRepository = (*lot1aSessionRepo)(nil)
	_ ports.SessionUsageRepository = (*sessionRefStubRepo)(nil)
	_ ports.SessionUsageRepository = (*stubSessionRepo)(nil)
	_ ports.SessionUsageRepository = (*turnFailureSessions)(nil)
	_ ports.SessionUsageRepository = (*sessionCapsStubRepo)(nil)
	_ ports.SessionUsageRepository = (*sessionActivityStubRepo)(nil)
)

// --- *welcomeMockSessionRepo ---

func (m *welcomeMockSessionRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *stubSessionRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *turnFailureSessions) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}

// --- *sessionCapsStubRepo ---

func (r *sessionCapsStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}

// --- *sessionActivityStubRepo ---

func (r *sessionActivityStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
