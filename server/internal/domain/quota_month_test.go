package domain

import (
	"testing"
	"time"
)

// monthReadings burns `perDay` points a day since the first of December, read every hour,
// after a November that ended at 40 %.
func monthReadings(now time.Time, perDay float64) []QuotaReading {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	var out []QuotaReading
	for at := start.Add(-72 * time.Hour); at.Before(start); at = at.Add(time.Hour) {
		out = append(out, QuotaReading{At: at, Utilization: 40 + perDay*at.Sub(start).Hours()/24, ResetsAt: &start})
	}
	for at := start.Add(time.Hour); !at.After(now); at = at.Add(time.Hour) {
		out = append(out, QuotaReading{At: at, Utilization: perDay * at.Sub(start).Hours() / 24, ResetsAt: &end})
	}
	return out
}

func TestQuotaMonthStart(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	readings := monthReadings(now, 0.2)
	start := QuotaMonthStart("cycle", readings)
	if start == nil || !start.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("the last reset seen starts the period, got %v", start)
	}
	for _, r := range QuotaPeriodReadings(readings) {
		if r.At.Before(*start) {
			t.Fatalf("a reading of the former period is left in: %v", r.At)
		}
	}
	// Nothing known before the period: a month before its reset.
	if got := QuotaMonthStart("month", QuotaPeriodReadings(readings)); got == nil || !got.Equal(*start) {
		t.Errorf("without a reset seen, got %v", got)
	}
	if got := QuotaMonthStart("week", readings); got != nil {
		t.Errorf("a week is not a month, got %v", got)
	}
	// A cycle of one day, as its resets tell.
	today := now.Truncate(24 * time.Hour)
	tomorrow := today.Add(24 * time.Hour)
	daily := []QuotaReading{{At: today.Add(-time.Hour), ResetsAt: &today}, {At: now, ResetsAt: &tomorrow}}
	if got := QuotaMonthStart("cycle", daily); got != nil {
		t.Errorf("a daily cycle is not a month, got %v", got)
	}
	if got := monthBefore(time.Date(2027, 3, 31, 8, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2027, 2, 28, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("a month before March 31st: %v", got)
	}
}

func TestForecastMonthGoesToItsEnd(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	readings := monthReadings(now, 0.2)
	if f := ForecastQuota(readings, now); f == nil || f.Verdict != QuotaUnknown {
		t.Fatalf("a history three times as long as what is left is missing here, got %+v", f)
	}
	f := ForecastMonth(readings, now)
	if f == nil || f.Verdict != QuotaHolds || len(f.Points) != 2 {
		t.Fatalf("0.2 point a day holds, got %+v", f)
	}
	// 0.2 point a day for 31 days.
	end := f.Points[1]
	if end.Low > 6.21 || end.High < 6.19 || end.High-end.Low > 1 {
		t.Errorf("a steady pace ends between %.1f and %.1f, want 6.2 in a narrow range", end.Low, end.High)
	}
	if f := ForecastMonth(monthReadings(now, 8), now); f.Verdict != QuotaRunsOut || f.FullAt.Before(now) {
		t.Errorf("8 points a day run out on the 13th, got %+v", f)
	}
	if f := ForecastMonth(readings[len(readings)-24:], now); f == nil || f.Verdict != QuotaUnknown {
		t.Errorf("one day of history says nothing of three weeks, got %+v", f)
	}
}

// What was used while nothing was measured does not make the pace of the day it came back.
func TestForecastMonthAfterAGap(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var readings []QuotaReading
	for _, r := range monthReadings(now, 1) {
		if at := now.Sub(r.At); at > 48*time.Hour || at < 2*time.Hour {
			readings = append(readings, r)
		}
	}
	f := ForecastMonth(readings, now)
	if f == nil || len(f.Points) != 2 || f.Points[1].High > 33 || f.Points[1].Low < 29 {
		t.Errorf("one point a day ends at 31, gap or not, got %+v", f)
	}
}

// Half of the month burned in one day: full before its reset perhaps, but when is not known.
func TestForecastMonthAfterOneBusyDay(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	burst := now.Add(-24 * time.Hour)
	readings := monthReadings(now, 0.1)
	for i := range readings {
		if at := readings[i].At; at.After(burst) {
			readings[i].Utilization += 2 * at.Sub(burst).Hours()
		}
	}
	f := ForecastMonth(readings, now)
	if f == nil || f.Verdict != QuotaLikelyRunsOut {
		t.Fatalf("one busy day does not make it sure, got %+v", f)
	}
	if f.FullAt == nil || f.FullEarliest == nil || f.FullAt.Sub(*f.FullEarliest) < 72*time.Hour {
		t.Errorf("at that day's pace it would be full days earlier, got %v and %v", f.FullEarliest, f.FullAt)
	}
}
