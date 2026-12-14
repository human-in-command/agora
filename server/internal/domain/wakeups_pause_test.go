package domain

import (
	"testing"
	"time"
)

func TestWakeupsPausedIsOffByDefault(t *testing.T) {
	if DefaultWakeupsPaused {
		t.Fatalf("DefaultWakeupsPaused must be false by default")
	}
}

func TestPlanWakeupsResumeRecurringIntervalAdvancesStrictlyFuture(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 12, 0, 0, time.UTC)
	interval := 300 // 5m
	first := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	ends := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)

	actions := PlanWakeupsResume([]PausedWakeup{
		{
			ID:              1,
			FirstFireAt:     first,
			IntervalSeconds: &interval,
			EndsAt:          ends,
			NextFireAt:      first,
		},
	}, now, time.UTC)

	if len(actions) != 1 {
		t.Fatalf("len(actions) = %d, want 1", len(actions))
	}
	got := actions[0]
	wantNext := time.Date(2026, 12, 13, 10, 15, 0, 0, time.UTC)
	if got.ID != 1 || got.Kind != WakeupResumeReschedule || got.NextFireAt == nil || !got.NextFireAt.Equal(wantNext) {
		t.Fatalf("got %+v, want reschedule to %v", got, wantNext)
	}
}

func TestPlanWakeupsResumeRecurringIntervalExactBoundaryMovesNext(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 15, 0, 0, time.UTC)
	interval := 300 // 5m
	first := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	ends := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)

	actions := PlanWakeupsResume([]PausedWakeup{
		{
			ID:              2,
			FirstFireAt:     first,
			IntervalSeconds: &interval,
			EndsAt:          ends,
			NextFireAt:      now,
		},
	}, now, time.UTC)

	if len(actions) != 1 {
		t.Fatalf("len(actions) = %d, want 1", len(actions))
	}
	wantNext := time.Date(2026, 12, 13, 10, 20, 0, 0, time.UTC)
	if actions[0].Kind != WakeupResumeReschedule || actions[0].NextFireAt == nil || !actions[0].NextFireAt.Equal(wantNext) {
		t.Fatalf("got %+v, want reschedule strictly after now to %v", actions[0], wantNext)
	}
}

func TestPlanWakeupsResumeRecurringPastEndsAtStops(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 12, 0, 0, time.UTC)
	interval := 300 // 5m
	first := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	ends := time.Date(2026, 12, 13, 10, 10, 0, 0, time.UTC)

	actions := PlanWakeupsResume([]PausedWakeup{
		{
			ID:              3,
			FirstFireAt:     first,
			IntervalSeconds: &interval,
			EndsAt:          ends,
			NextFireAt:      first,
		},
	}, now, time.UTC)

	if len(actions) != 1 {
		t.Fatalf("len(actions) = %d, want 1", len(actions))
	}
	got := actions[0]
	if got.ID != 3 || got.Kind != WakeupResumeStop || got.NextFireAt != nil || got.EndReason != WakeupEndReasonEndedDuringPause {
		t.Fatalf("got %+v, want stop with reason %q", got, WakeupEndReasonEndedDuringPause)
	}
}

func TestPlanWakeupsResumeWeekdaySchedule(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("load Europe/Paris: %v", err)
	}
	// Monday 2026-12-14 09:00 Paris (08:00 UTC) -> Mon/Wed/Fri (1,3,5).
	first := time.Date(2026, 12, 14, 9, 0, 0, 0, paris).UTC()
	// Resume on Wednesday 2026-12-16 10:00 Paris -> next strictly future is Friday 2026-12-18 09:00 Paris.
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, paris).UTC()
	endsFuture := time.Date(2026, 12, 31, 23, 0, 0, 0, paris).UTC()
	endsPassed := time.Date(2026, 12, 17, 23, 0, 0, 0, paris).UTC()

	actions := PlanWakeupsResume([]PausedWakeup{
		{ID: 10, FirstFireAt: first, Days: "1,3,5", EndsAt: endsFuture, NextFireAt: first},
		{ID: 11, FirstFireAt: first, Days: "1,3,5", EndsAt: endsPassed, NextFireAt: first},
	}, now, paris)

	if len(actions) != 2 {
		t.Fatalf("len(actions) = %d, want 2", len(actions))
	}
	wantFri := time.Date(2026, 12, 18, 9, 0, 0, 0, paris).UTC()
	if actions[0].Kind != WakeupResumeReschedule || actions[0].NextFireAt == nil || !actions[0].NextFireAt.Equal(wantFri) {
		t.Fatalf("action[0] = %+v, want reschedule to %v", actions[0], wantFri)
	}
	if actions[1].Kind != WakeupResumeStop || actions[1].NextFireAt != nil || actions[1].EndReason != WakeupEndReasonEndedDuringPause {
		t.Fatalf("action[1] = %+v, want stop", actions[1])
	}
}

func TestPlanWakeupsResumeStaggersOneShotsAndSkipsFuture(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	interval := 600
	past1 := now.Add(-30 * time.Minute)
	past2 := now.Add(-20 * time.Minute)
	past3 := now.Add(-5 * time.Minute)
	future := now.Add(15 * time.Minute)

	actions := PlanWakeupsResume([]PausedWakeup{
		{ID: 101, FirstFireAt: past1, EndsAt: past1, NextFireAt: past1},                                          // one-shot #0
		{ID: 102, FirstFireAt: past2, IntervalSeconds: &interval, EndsAt: now.Add(time.Hour), NextFireAt: past2}, // recurring
		{ID: 103, FirstFireAt: past2, EndsAt: past2, NextFireAt: past2},                                          // one-shot #1
		{ID: 104, FirstFireAt: future, EndsAt: future, NextFireAt: future},                                       // not overdue -> skipped
		{ID: 105, FirstFireAt: past3, EndsAt: past3, NextFireAt: past3},                                          // one-shot #2
	}, now, time.UTC)

	if len(actions) != 4 {
		t.Fatalf("len(actions) = %d, want 4 (future wakeup skipped)", len(actions))
	}
	if actions[0].ID != 101 || actions[0].Kind != WakeupResumeReschedule || !actions[0].NextFireAt.Equal(now) {
		t.Fatalf("one-shot #0 = %+v, want now (%v)", actions[0], now)
	}
	if actions[1].ID != 102 || actions[1].Kind != WakeupResumeReschedule || !actions[1].NextFireAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("recurring = %+v, want %v", actions[1], now.Add(10*time.Minute))
	}
	if actions[2].ID != 103 || actions[2].Kind != WakeupResumeReschedule || !actions[2].NextFireAt.Equal(now.Add(10*time.Second)) {
		t.Fatalf("one-shot #1 = %+v, want now+10s", actions[2])
	}
	if actions[3].ID != 105 || actions[3].Kind != WakeupResumeReschedule || !actions[3].NextFireAt.Equal(now.Add(20*time.Second)) {
		t.Fatalf("one-shot #2 = %+v, want now+20s", actions[3])
	}
}
