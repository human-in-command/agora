package domain

import "time"

// What may be done with a session that went to sleep in a warm hibernation.
//
// Such a session is stored as ended and keeps a hibernated handoff: no process
// runs. A message in one of its own open threads wakes it, and an invitation by
// its code reaches it too, without a thread of its own. One question follows, and
// it is answered here once, for the command line and the interface alike: may it
// be ended. What exists is listed: a sleeping session keeps its place in the
// lists, and the end-without-thread loop ends it when no thread is open.

// SessionIsSleeping reports whether an ended session is asleep rather than
// finished: its ended_at is set and it holds a hibernated handoff.
func SessionIsSleeping(endedAt *time.Time, hibernated bool) bool {
	return endedAt != nil && hibernated
}

// SessionEndable reports whether ending is a real gesture. A running session is
// ended; a sleeping one is woken only to be ended — its sleep is cancelled, its
// note stays readable, and nothing is asked of a host because no process runs.
func SessionEndable(endedAt *time.Time, hibernated bool) bool {
	return endedAt == nil || SessionIsSleeping(endedAt, hibernated)
}
