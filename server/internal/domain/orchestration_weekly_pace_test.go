package domain

import (
	"math"
	"testing"
	"time"
)

// GH #112: weekly pressure follows the reset date with or without a 5-hour
// window, and the weekly brake spares an account behind its pace unless the
// window is nearly exhausted.
func TestWeeklyPressureFollowsResetPace(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	in := func(h int) *time.Time { r := now.Add(time.Duration(h) * time.Hour); return &r }
	elapsed := func(h int) float64 { return 100.0 * (168.0 - float64(h)) / 168.0 }

	cases := []struct {
		name   string
		quotas map[string]float64
		reset  *time.Time
		want   float64
	}{
		// Without a 5-hour window: lead over the pace plus a usage floor; the
		// brake scales with the lead.
		{"week only, behind pace, 1 day left", map[string]float64{"semaine": 80}, in(24), 80 * WeekOnlyPaceFloor},
		{"week only, ahead of pace, 4 days left", map[string]float64{"semaine": 60}, in(96), (60 - elapsed(96)) + 60*WeekOnlyPaceFloor},
		{"week only, slightly ahead, partial brake", map[string]float64{"semaine": 80}, in(42), (70 + 10*WeekOverheatWeight) * (80 - elapsed(42)) / WeekBrakeRampPts},
		{"week only, unknown reset keeps flat weight and brake", map[string]float64{"semaine": 80}, nil, 70 + 10*WeekOverheatWeight},
		// With a 5-hour window: 5h plus lead, brake as a separate candidate.
		{"with 5h, behind pace, 1 day left", map[string]float64{"5h": 20, "semaine": 80}, in(24), 20},
		{"with 5h, ahead of pace, 4 days left", map[string]float64{"5h": 20, "semaine": 60}, in(96), 20 + (60 - elapsed(96))},
		{"with 5h, unknown reset keeps full brake", map[string]float64{"5h": 20, "semaine": 80}, nil, 70 + 10*WeekOverheatWeight},
		// Nearly exhausted: the brake comes back whatever the pace.
		{"week only, exhausted behind pace", map[string]float64{"semaine": 98}, in(3), 70 + 28*WeekOverheatWeight},
		{"with 5h, exhausted behind pace", map[string]float64{"5h": 10, "semaine": 98}, in(3), 70 + 28*WeekOverheatWeight},
		{"week only, exhaustion ramp", map[string]float64{"semaine": 95}, in(6), (70 + 25*WeekOverheatWeight) * (95 - WeekExhaustionStart) / (WeekExhaustionFull - WeekExhaustionStart)},
		// Below the ramp, a behind-pace account stays fully usable.
		{"week only, behind pace just below the ramp", map[string]float64{"semaine": 93}, in(6), 93 * WeekOnlyPaceFloor},
	}
	got := map[string]float64{}
	for _, tc := range cases {
		acc := QuotaAccount{Provider: "google", Quotas: tc.quotas, Now: now}
		if tc.reset != nil {
			acc.Resets = map[string]*time.Time{"semaine": tc.reset}
		}
		p := acc.Pressure()
		if math.Abs(p-tc.want) > 1e-6 {
			t.Errorf("%s: pressure = %v, want %v", tc.name, p, tc.want)
		}
		got[tc.name] = p
	}

	// An account behind its pace near its reset must look less loaded than one
	// far ahead of its pace with days left.
	pairs := [][2]string{
		{"week only, behind pace, 1 day left", "week only, ahead of pace, 4 days left"},
		{"with 5h, behind pace, 1 day left", "with 5h, ahead of pace, 4 days left"},
	}
	for _, pr := range pairs {
		if got[pr[0]] >= got[pr[1]] {
			t.Errorf("%q (%v) should be below %q (%v)", pr[0], got[pr[0]], pr[1], got[pr[1]])
		}
	}
	// A nearly exhausted account stays avoided against one far ahead of its pace.
	if got["week only, exhausted behind pace"] <= got["week only, ahead of pace, 4 days left"] {
		t.Errorf("exhausted account must stay above an ahead-of-pace one")
	}
}
