package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.SessionUsageRepository = (*f1StubSessionRepo)(nil)

func (r *f1StubSessionRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListUsageSessions(context.Context, int64, time.Time, time.Time) ([]ports.UsageSessionRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListSessionMessageCounts(context.Context, []int64, time.Time, time.Time) (map[int64]ports.SessionMessageCounts, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListOwnerQuotaHistoryInRange(context.Context, int64, time.Time, time.Time) ([]domain.QuotaHistorySample, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListOwnerAccountUsageSummary(context.Context, int64, time.Time) (ports.OwnerAccountUsageSummary, error) {
	return ports.OwnerAccountUsageSummary{}, nil
}
func (r *f1StubSessionRepo) ListUsageCacheMinutes(context.Context, []int64, time.Time, time.Time) (map[int64][]domain.UsageCacheMinute, error) {
	return nil, nil
}
