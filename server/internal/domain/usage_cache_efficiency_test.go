package domain

import (
	"testing"
	"time"
)

func cacheTestTimes() (since, until time.Time) {
	since = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	until = since.Add(2 * time.Hour)
	return since, until
}

func TestComputeSessionCacheEfficiencyContinuousWorkHasNoColdReload(t *testing.T) {
	since, until := cacheTestTimes()
	startedAt := since
	minutes := make([]UsageCacheMinute, 0, 12)
	for i := 0; i < 12; i++ {
		minutes = append(minutes, UsageCacheMinute{
			Minute: since.Add(time.Duration(i) * time.Minute),
			Input:  3_000, CacheRead: 40_000, CacheWrite: 1_000,
		})
	}
	eff := ComputeSessionCacheEfficiency(startedAt, since, until, minutes)
	if eff == nil {
		t.Fatal("continuous session must produce an efficiency result")
	}
	if eff.ColdReloadEvents != 0 || eff.ColdReloadTokens != 0 {
		t.Fatalf("continuous work must have no cold reload, got %+v", eff.ColdReloadEvents)
	}
	if eff.StartupUncachedTokens != 4_000 {
		t.Fatalf("first minute within 5m of start is startup, got %d", eff.StartupUncachedTokens)
	}
	if eff.GapActive.Events != 11 {
		t.Fatalf("expected 11 active-gap minutes, got %d", eff.GapActive.Events)
	}
	if eff.HitRatePct == nil || *eff.HitRatePct != 90.9 {
		t.Fatalf("unexpected hit rate %v", eff.HitRatePct)
	}
}

func TestComputeSessionCacheEfficiencyWarmClaudePauseIsNotCold(t *testing.T) {
	since, until := cacheTestTimes()
	minutes := []UsageCacheMinute{
		{Minute: since, Input: 3_000, CacheRead: 150_000, CacheWrite: 2_000},
		{Minute: since.Add(1 * time.Minute), Input: 3_000, CacheRead: 150_000, CacheWrite: 1_000},
		// 20-minute pause, then a warm restart that still hits the cache.
		{Minute: since.Add(21 * time.Minute), Input: 5_000, CacheRead: 250_000, CacheWrite: 1_000},
		{Minute: since.Add(22 * time.Minute), Input: 3_000, CacheRead: 150_000, CacheWrite: 1_000},
	}
	eff := ComputeSessionCacheEfficiency(since, since, until, minutes)
	if eff == nil || eff.ColdReloadEvents != 0 || eff.ColdReloadTokens != 0 {
		t.Fatalf("warm 20m pause with ~98%% hit rate is not a cold reload: %+v", eff)
	}
	if eff.Gap5to30m.Events != 1 {
		t.Fatalf("expected the post-pause minute in gap_5_30m, got %+v", eff.Gap5to30m)
	}
}

func TestComputeSessionCacheEfficiencyCursorShortCacheExpiryIsCold(t *testing.T) {
	since, until := cacheTestTimes()
	minutes := []UsageCacheMinute{
		{Minute: since, Input: 2_000, CacheRead: 30_000, CacheWrite: 1_000},
		{Minute: since.Add(1 * time.Minute), Input: 2_000, CacheRead: 30_000, CacheWrite: 1_000},
		// 8-minute pause: the 5-minute cache expired, the reload is uncached.
		{Minute: since.Add(9 * time.Minute), Input: 60_000, CacheRead: 0},
	}
	eff := ComputeSessionCacheEfficiency(since, since, until, minutes)
	if eff == nil {
		t.Fatal("expected a result")
	}
	if eff.ColdReloadEvents != 1 {
		t.Fatalf("short-cache expiry after an 8m pause must be one cold reload, got %+v", eff)
	}
	if eff.ColdReloadTokens < CacheColdReloadMinExcess {
		t.Fatalf("cold reload tokens %d must reach the minimum excess", eff.ColdReloadTokens)
	}
	if eff.ColdReloadSharePct == nil {
		t.Fatal("cold reload share must be set when uncached > 0")
	}
}

func TestComputeSessionCacheEfficiencyOneHourExpiryIsCold(t *testing.T) {
	since, until := cacheTestTimes()
	minutes := []UsageCacheMinute{
		{Minute: since, Input: 2_000, CacheRead: 40_000, CacheWrite: 1_000},
		{Minute: since.Add(1 * time.Minute), Input: 2_000, CacheRead: 40_000, CacheWrite: 1_000},
		// 65-minute pause: even a 1-hour cache expired.
		{Minute: since.Add(66 * time.Minute), Input: 80_000, CacheRead: 0, CacheWrite: 2_000},
	}
	eff := ComputeSessionCacheEfficiency(since, since, until, minutes)
	if eff == nil || eff.ColdReloadEvents != 1 {
		t.Fatalf("65m pause must be a cold reload in gap_over_60m: %+v", eff)
	}
	if eff.GapOver60m.Events != 1 {
		t.Fatalf("expected the post-pause minute in gap_over_60m, got %+v", eff.GapOver60m)
	}
}

func TestComputeSessionCacheEfficiencyToolWithoutCacheWriteIsCold(t *testing.T) {
	since, until := cacheTestTimes()
	minutes := []UsageCacheMinute{
		// Gemini/GLM-style minutes: no cache_write at all.
		{Minute: since, Input: 2_000, CacheRead: 20_000},
		{Minute: since.Add(1 * time.Minute), Input: 2_000, CacheRead: 20_000},
		// 70-minute pause, then a pure input spike.
		{Minute: since.Add(71 * time.Minute), Input: 70_000, CacheRead: 0},
	}
	eff := ComputeSessionCacheEfficiency(since, since, until, minutes)
	if eff == nil || eff.ColdReloadEvents != 1 {
		t.Fatalf("input spike after a 70m pause without cache_write must be cold: %+v", eff)
	}
	if eff.ColdReloadTokens < CacheColdReloadMinExcess {
		t.Fatalf("cold reload tokens %d below minimum excess", eff.ColdReloadTokens)
	}
}

func TestComputeSessionCacheEfficiencyLookbackBeforeSinceSetsGap(t *testing.T) {
	since, until := cacheTestTimes()
	startedAt := since.Add(-6 * time.Hour)
	minutes := []UsageCacheMinute{
		{Minute: since.Add(-29 * time.Minute), Input: 2_000, CacheRead: 20_000, CacheWrite: 1_000},
		// 59-minute gap carried from before the window: not startup, gap_30_60m.
		{Minute: since.Add(30 * time.Minute), Input: 2_000, CacheRead: 20_000, CacheWrite: 1_000},
	}
	eff := ComputeSessionCacheEfficiency(startedAt, since, until, minutes)
	if eff == nil {
		t.Fatal("expected a result")
	}
	if eff.Gap30to60m.Events != 1 {
		t.Fatalf("lookback gap must classify the first in-window minute, got %+v", eff.Gap30to60m)
	}
	if eff.StartupUncachedTokens != 0 {
		t.Fatalf("old session is never startup, got %d", eff.StartupUncachedTokens)
	}
}

func TestComputeSessionCacheEfficiencyEmptyWindowReturnsNil(t *testing.T) {
	since, until := cacheTestTimes()
	if got := ComputeSessionCacheEfficiency(since, since, until, nil); got != nil {
		t.Fatalf("empty minutes must return nil, got %+v", got)
	}
	zero := []UsageCacheMinute{{Minute: since}}
	if got := ComputeSessionCacheEfficiency(since, since, until, zero); got != nil {
		t.Fatalf("zero-token minutes must return nil, got %+v", got)
	}
}

func TestAggregateToolCacheEfficiency(t *testing.T) {
	since, until := cacheTestTimes()
	cold := ComputeSessionCacheEfficiency(since, since, until, []UsageCacheMinute{
		{Minute: since, Input: 2_000, CacheRead: 30_000, CacheWrite: 1_000},
		{Minute: since.Add(1 * time.Minute), Input: 2_000, CacheRead: 30_000, CacheWrite: 1_000},
		{Minute: since.Add(66 * time.Minute), Input: 80_000},
	})
	warm := ComputeSessionCacheEfficiency(since, since, until, []UsageCacheMinute{
		{Minute: since, Input: 3_000, CacheRead: 90_000, CacheWrite: 1_000},
	})
	out := AggregateToolCacheEfficiency([]ToolCacheEfficiencyInput{
		{Tool: "gemini", Provider: "google", Efficiency: warm},
		{Tool: "claude-code", Provider: "anthropic", Efficiency: cold},
		{Tool: "claude-code", Provider: "anthropic", Efficiency: warm},
		{Tool: "claude-code", Provider: "anthropic"}, // nil efficiency: skipped
	})
	if len(out) != 2 {
		t.Fatalf("expected 2 tool rows, got %d", len(out))
	}
	if out[0].Tool != "claude-code" || out[0].Sessions != 2 || out[0].ColdReloadSessions != 1 {
		t.Fatalf("unexpected claude-code row: %+v", out[0])
	}
	if out[1].Tool != "gemini" || out[1].Sessions != 1 || out[1].ColdReloadSessions != 0 {
		t.Fatalf("unexpected gemini row: %+v", out[1])
	}
	if out[0].ColdReloadTokens < CacheColdReloadMinExcess || out[0].HitRatePct == nil || out[0].ColdReloadSharePct == nil {
		t.Fatalf("aggregated counters/percentages missing: %+v", out[0])
	}
	if empty := AggregateToolCacheEfficiency(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("aggregation must return a non-nil empty slice, got %+v", empty)
	}
}
