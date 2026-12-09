package httpapi

import (
	"strings"
	"testing"
	"time"
)

func TestWakeupCadenceNamesDaysAndEndYear(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	first := now.Add(time.Hour)
	for _, c := range []struct {
		days string
		end  time.Time
		want string
	}{
		{"1,2,3,4,5", now.AddDate(1, 0, 0), "every weekday (Mon-Fri) at 11:00, until 10/12/2027 10:00 "},
		{"6,7", now.AddDate(0, 0, 10), "every Sat and Sun at 11:00, until 20/12 10:00 "},
		{"1,2,3,4,5,6,7", now.Add(3 * time.Hour), "every day at 11:00, until 13:00 "},
		{"1,4", now.AddDate(0, 0, 10), "every Mon, Thu at 11:00, "},
	} {
		got := buildWakeupPresentation(now, first, c.end, nil, c.days, &first, nil, paris).Cadence
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("days %q: %q, want prefix %q", c.days, got, c.want)
		}
	}
	once := now.AddDate(0, 1, 0)
	if got := buildWakeupPresentation(now, once, once, nil, "", &once, nil, paris).Cadence; got != "once, on 10/01/2027 10:00" {
		t.Errorf("one-off next year: %q", got)
	}
	if got := buildWakeupPresentation(now, once, once, nil, "", &once, nil, nil).Cadence; got != "once, on 10/01/2027 09:00" {
		t.Errorf("no zone configured, want UTC: %q", got)
	}
}
