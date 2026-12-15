package domain

import "time"

// Defaults for silent-unanswered session detection: a session looks online
// while its machine heartbeat is fresh, and is silent once several incoming
// thread messages have waited unanswered long enough.
const (
	DefaultSilentMaxMachineAge = 5 * time.Minute
	DefaultSilentMinUnanswered = 2
	DefaultSilentMinWait       = 30 * time.Minute
)

// SilentSessionInput captures the durable facts about one open session facing
// unanswered incoming thread messages.
type SilentSessionInput struct {
	MachineLastSeenAt  time.Time
	DeliveryBlocked    bool
	InTurn             bool
	UnansweredCount    int
	OldestUnansweredAt *time.Time
}

// EvaluateSilentUnanswered reports how long the oldest unanswered message has
// waited and whether the session counts as silently unanswered: the machine
// heartbeat is fresh, delivery is not blocked, the session is not busy in a
// turn, and at least minUnanswered messages have waited at least minWait.
func EvaluateSilentUnanswered(in SilentSessionInput, now time.Time, maxMachineAge time.Duration, minUnanswered int, minWait time.Duration) (time.Duration, bool) {
	if in.MachineLastSeenAt.IsZero() || now.Sub(in.MachineLastSeenAt) > maxMachineAge {
		return 0, false
	}
	if in.DeliveryBlocked || in.InTurn {
		return 0, false
	}
	if in.UnansweredCount < minUnanswered || in.OldestUnansweredAt == nil {
		return 0, false
	}
	waited := now.Sub(*in.OldestUnansweredAt)
	if waited < minWait {
		return 0, false
	}
	return waited, true
}
