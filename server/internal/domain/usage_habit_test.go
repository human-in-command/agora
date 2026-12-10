package domain

import (
	"testing"
	"time"
)

func TestLastHourStartEndsWithTheCurrentMinute(t *testing.T) {
	now := time.Date(2026, 12, 2, 15, 3, 10, 0, time.UTC)
	if got, want := LastHourStart(now), time.Date(2026, 12, 2, 14, 4, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("LastHourStart = %v, want %v", got, want)
	}
}

func TestHabitDaysMeasured(t *testing.T) {
	start := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ago  time.Duration
		want int
	}{
		{"measured for less than a day", 23 * time.Hour, 0},
		{"one whole hour, a day before", 24 * time.Hour, 1},
		{"the third day's hour only partly measured", 72*time.Hour - time.Minute, 2},
		{"never more than the days compared", 9 * 24 * time.Hour, HabitDays},
		{"the oldest minute is inside the last hour", -time.Minute, 0},
	}
	for _, c := range cases {
		oldest := start.Add(-c.ago)
		if got := HabitDaysMeasured(start, &oldest); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if got := HabitDaysMeasured(start, nil); got != 0 {
		t.Errorf("nothing measured: got %d, want 0", got)
	}
}
