package domain

import (
	"math"
	"testing"
	"time"
)

// steadyReadings is a quota read every half hour for `days`, burning `perHour` points an
// hour from `from`, with a weekly reset `left` after the last reading.
func steadyReadings(now time.Time, days int, from, perHour float64, left time.Duration) []QuotaReading {
	reset := now.Add(left)
	var out []QuotaReading
	start := now.Add(-time.Duration(days) * 24 * time.Hour)
	for at := start; !at.After(now); at = at.Add(30 * time.Minute) {
		out = append(out, QuotaReading{At: at, Utilization: from + perHour*at.Sub(start).Hours() + 0.1, ResetsAt: &reset})
	}
	return out
}

func TestForecastQuotaSteadyPace(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	// Ten days at a quarter of a point an hour: 60 points burned.
	f := ForecastQuota(steadyReadings(now, 10, 20, 0.25, 72*time.Hour), now)
	if f == nil || f.Verdict != QuotaHolds {
		t.Fatalf("72 h at 0.25 point an hour from 80%% should hold, got %+v", f)
	}
	f = ForecastQuota(steadyReadings(now, 10, 35, 0.25, 72*time.Hour), now)
	if f == nil || f.Verdict != QuotaRunsOut {
		t.Fatalf("95%% should run out within 72 h, got %+v", f)
	}
	// 4.9 points left: 19 h 36.
	if want := now.Add(19*time.Hour + 36*time.Minute); math.Abs(f.FullAt.Sub(want).Hours()) > 1 {
		t.Errorf("full at %s, want about %s", f.FullAt, want)
	}
	if f.FullEarliest.After(*f.FullAt) || f.FullLatest.Before(*f.FullAt) {
		t.Errorf("the margin %s..%s does not hold %s", f.FullEarliest, f.FullLatest, f.FullAt)
	}
}

func TestForecastQuotaSaysNothingItDoesNotKnow(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if f := ForecastQuota(nil, now); f != nil {
		t.Errorf("no reading: got %+v", f)
	}
	if f := ForecastQuota(steadyReadings(now.Add(-4*time.Hour), 10, 20, 0.1, 72*time.Hour), now); f != nil {
		t.Errorf("old reading: got %+v", f)
	}
	past := steadyReadings(now, 10, 20, 0.1, -time.Hour)
	if f := ForecastQuota(past, now); f != nil {
		t.Errorf("reset already past: got %+v", f)
	}
	f := ForecastQuota(steadyReadings(now, 1, 20, 0.1, 72*time.Hour), now)
	if f == nil || f.Verdict != QuotaUnknown || len(f.Points) != 0 {
		t.Errorf("one day of history says nothing about the next three: got %+v", f)
	}
	full := steadyReadings(now, 10, 100, 0, 72*time.Hour)
	if f := ForecastQuota(full, now); f == nil || f.Verdict != QuotaFull {
		t.Errorf("already full: got %+v", f)
	}
}

// A quota left alone for a day is not foreseen full on what it burned earlier in the week.
func TestForecastQuotaAtRest(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	reset := now.Add(70 * time.Hour)
	used := func(at time.Time) float64 {
		// Two points an hour during eight hours, every fourth day, the last one three days ago.
		hours := at.Sub(now.Add(-19 * 24 * time.Hour)).Hours()
		cycle := math.Floor(hours / 96)
		return 5 + 16*cycle + 2*math.Min(8, hours-96*cycle)
	}
	var readings []QuotaReading
	for at := now.Add(-19 * 24 * time.Hour); !at.After(now); at = at.Add(30 * time.Minute) {
		readings = append(readings, QuotaReading{At: at, Utilization: used(at) - 0.5, ResetsAt: &reset})
	}
	f := ForecastQuota(readings, now)
	if f == nil || f.FullAt != nil || (f.Verdict != QuotaLikelyHolds && f.Verdict != QuotaHolds) {
		t.Fatalf("three days at rest should hold, got %+v", f)
	}
	if f.UsualPace <= 0 {
		t.Errorf("the usual pace is still told, got %v", f.UsualPace)
	}
	last := f.Points[len(f.Points)-1]
	if last.High <= last.Mid {
		t.Errorf("the margin keeps the past bursts in mind, got %+v", last)
	}
}

func TestQuotaBurnSurvivesAReset(t *testing.T) {
	at := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	var readings []QuotaReading
	for i, v := range []float64{90, 95, 2, 5, 4.5} {
		readings = append(readings, QuotaReading{At: at.Add(time.Duration(i) * time.Hour), Utilization: v})
	}
	b := newQuotaBurn(readings)
	// +5, then 2 since the reset, +3, and a small sliding decrease that burns nothing.
	if got := b.total[len(b.total)-1]; got != 10 {
		t.Errorf("burned %v points, want 10", got)
	}
	if got := b.until(at.Add(30 * time.Minute)); got != 2.5 {
		t.Errorf("half way between two readings: %v, want 2.5", got)
	}
}

func TestParseUsageWindow(t *testing.T) {
	for name, bars := range map[string]int{"15m": 15, "1h": 30, "6h": 36, "24h": 48, "7d": 42} {
		if w := ParseUsageWindow(name); w.Name != name || w.Bars() != bars {
			t.Errorf("%s: got %s with %d bars, want %d", name, w.Name, w.Bars(), bars)
		}
	}
	if w := ParseUsageWindow("7j"); w.Name != "24h" {
		t.Errorf("an unknown window reads as 24h, got %s", w.Name)
	}
}
