package domain

import "time"

// What may be done with a session that went to sleep in a warm hibernation.
//
// Such a session is stored as ended and keeps a hibernated handoff: no process
// runs. A message in one of its own open threads wakes it, and an invitation by
// its code reaches it too, without a thread of its own. Two questions follow, and
// they are answered here once, for the command line, the interface and the lists
// alike: may it be ended, and does it still belong to the lists.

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

// SleepingSessionHiddenFromLists reports whether a sleeping session leaves the
// lists. It belongs to them while it keeps an open, unarchived thread: that is
// where a message would reach it, and what shows the operator it is still wired to
// something. With none it is asleep for nobody, so it hides — a listing rule, not a
// claim that nothing can wake it, since an invitation by its code still reaches it.
// Nothing is deleted: a reopened thread lists it again.
func SleepingSessionHiddenFromLists(sleeping bool, openThreads int) bool {
	return sleeping && openThreads == 0
}
