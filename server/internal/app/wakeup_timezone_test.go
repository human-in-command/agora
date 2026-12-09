package app

import (
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// A Monday 23:00 wake-up in Los Angeles is a Tuesday in UTC: the weekday must be
// judged in the instance zone, when the wake-up is set and each time it recurs.
func TestWakeupWeekdayFollowsInstanceZone(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) // a Wednesday
	times := 3
	for _, c := range []struct {
		name              string
		loc               *time.Location
		first, next, ends time.Time
	}{
		{"instance zone", la,
			time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 29, 7, 0, 0, 0, time.UTC)},
		{"default UTC", nil,
			time.Date(2026, 12, 14, 23, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 21, 23, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)},
	} {
		res, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
			To: "23:00", Every: "mon", Times: &times, Location: c.loc,
		}, now)
		if ref != nil {
			t.Fatalf("%s: refused: %s", c.name, ref.Why)
		}
		if !res.FirstFireAt.Equal(c.first) || !res.EndsAt.Equal(c.ends) {
			t.Errorf("%s: first %s, ends %s, want %s and %s", c.name, res.FirstFireAt, res.EndsAt, c.first, c.ends)
		}
		row := ports.WorkerWakeupRow{FirstFireAt: res.FirstFireAt, Days: res.Days, EndsAt: res.EndsAt}
		next := computeNextWakeupFire(row, res.FirstFireAt, c.loc)
		if next == nil || !next.Equal(c.next) {
			t.Errorf("%s: next %v, want %s", c.name, next, c.next)
		}
	}
}
