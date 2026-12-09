package domain

import (
	"testing"
	"time"
)

func TestWakeupDayAliases(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC) // a Thursday
	times := 3
	for every, want := range map[string]string{
		"weekdays":     "1,2,3,4,5",
		"Weekend":      "6,7",
		"daily":        "1,2,3,4,5,6,7",
		"mon, weekend": "1,6,7",
		"mon,thu":      "1,4",
	} {
		res, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{To: "09:00", Every: every, Times: &times}, now)
		if ref != nil {
			t.Errorf("%q refused: %s", every, ref.Why)
			continue
		}
		if res.Days != want {
			t.Errorf("%q = %q, want %q", every, res.Days, want)
		}
	}
	if _, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{To: "09:00", Every: "someday", Times: &times}, now); ref == nil {
		t.Error("an unknown day must be refused")
	}
}
