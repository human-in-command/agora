package httpapi

import (
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestSessionAnswerWiring: the adapter hands the domain the state the runtime gives,
// plus the subscription and the measured progress, and shows what comes back (#895).
func TestSessionAnswerWiring(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	deliverer := "connector"
	heartbeat := now
	lastSeen := now
	busy := true
	presence := func() *ports.SessionPresence {
		return &ports.SessionPresence{InTurn: &busy, ActivityState: "working", LastSeenAt: now}
	}
	cases := []struct {
		name string
		in   sessionLiveStateInput
		want string
	}{
		{"a hibernated session on a suspended subscription will not wake",
			sessionLiveStateInput{Hibernated: true, Suspended: true}, domain.SessionStateWillNotAnswer},
		{"a hibernated session on a sound subscription stays hibernated",
			sessionLiveStateInput{Hibernated: true}, "hibernated"},
		{"a sleeping session whose process ended is still hibernated",
			sessionLiveStateInput{Hibernated: true, EndedAt: &heartbeat}, "hibernated"},
		{"a live session on a suspended subscription",
			sessionLiveStateInput{Deliverer: &deliverer, HeartbeatAt: &heartbeat, LastSeenAt: &lastSeen, Presence: presence(), Suspended: true},
			domain.SessionStateWillNotAnswer},
		// A long turn is a turn: nothing measures whether a tool was working, so
		// the server does not pretend to know (#895, #902 covers a mute turn).
		{"a long turn keeps its state",
			sessionLiveStateInput{Deliverer: &deliverer, HeartbeatAt: &heartbeat, LastSeenAt: &lastSeen, Presence: presence()},
			"busy"},
		{"an ended session keeps saying it ended",
			sessionLiveStateInput{EndedAt: &heartbeat, Suspended: true}, "ended"},
		{"a hibernated session whose host is out of reach stays out of reach",
			sessionLiveStateInput{Hibernated: true, HasDisconnection: true, Suspended: true}, "unreachable"},
	}
	for _, c := range cases {
		if got := deriveSessionLiveStateFull(now, c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
