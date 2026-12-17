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
func (m *welcomeMockSessionRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (m *welcomeMockSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (r *lot1aSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (r *sessionRefStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (r *stubSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (r *turnFailureSessions) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}

// --- *sessionCapsStubRepo ---

func (r *sessionCapsStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (r *sessionCapsStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}

// --- *sessionActivityStubRepo ---

func (r *sessionActivityStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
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
func (r *sessionActivityStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}
func (m *welcomeMockSessionRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
func (r *lot1aSessionRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
func (r *sessionRefStubRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
func (r *stubSessionRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
func (r *turnFailureSessions) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
func (r *sessionCapsStubRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
func (r *sessionActivityStubRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
