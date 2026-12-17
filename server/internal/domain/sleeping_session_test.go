package domain

import (
	"testing"
	"time"
)

// A sleeping session is ended and holds a hibernated handoff: it is endable
// like a running one, and it keeps its place in the lists (#1020).
func TestSleepingSessionRules(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		endedAt     *time.Time
		hibernated  bool
		wantSleep   bool
		wantEndable bool
	}{
		{
			name:        "a running session is endable",
			wantEndable: true,
		},
		{
			name:    "a sleeping session is endable",
			endedAt: &now, hibernated: true,
			wantSleep: true, wantEndable: true,
		},
		{
			name:    "a finished session is not endable",
			endedAt: &now,
		},
		{
			name:    "an ended session without hibernated handoff is finished, not asleep",
			endedAt: &now, hibernated: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sleeping := SessionIsSleeping(c.endedAt, c.hibernated)
			if sleeping != c.wantSleep {
				t.Fatalf("SessionIsSleeping() = %v, want %v", sleeping, c.wantSleep)
			}
			if got := SessionEndable(c.endedAt, c.hibernated); got != c.wantEndable {
				t.Fatalf("SessionEndable() = %v, want %v", got, c.wantEndable)
			}
		})
	}
}
