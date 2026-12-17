package domain

import (
	"testing"
	"time"
)

// A sleeping session is ended and holds a hibernated handoff: it is endable like
// a running one, and it leaves the lists only when no thread could wake it.
func TestSleepingSessionRules(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name         string
		endedAt      *time.Time
		hibernated   bool
		openThreads  int
		wantSleeping bool
		wantEndable  bool
		wantHidden   bool
	}{
		{
			name:        "a running session is endable and listed",
			wantEndable: true,
		},
		{
			name:    "a sleeping session with an open thread is endable and listed",
			endedAt: &now, hibernated: true, openThreads: 2,
			wantSleeping: true, wantEndable: true,
		},
		{
			name:    "a sleeping session without an open thread is endable and hidden",
			endedAt: &now, hibernated: true,
			wantSleeping: true, wantEndable: true, wantHidden: true,
		},
		{
			name:    "a finished session is not endable and hides nothing here",
			endedAt: &now,
		},
		{
			name:    "an ended session without hibernated handoff is finished, not asleep",
			endedAt: &now, hibernated: false, openThreads: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sleeping := SessionIsSleeping(c.endedAt, c.hibernated)
			if sleeping != c.wantSleeping {
				t.Fatalf("SessionIsSleeping() = %v, want %v", sleeping, c.wantSleeping)
			}
			if got := SessionEndable(c.endedAt, c.hibernated); got != c.wantEndable {
				t.Fatalf("SessionEndable() = %v, want %v", got, c.wantEndable)
			}
			if got := SleepingSessionHiddenFromLists(sleeping, c.openThreads); got != c.wantHidden {
				t.Fatalf("SleepingSessionHiddenFromLists() = %v, want %v", got, c.wantHidden)
			}
		})
	}
}
