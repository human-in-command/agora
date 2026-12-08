package delivery

// agora#23: a deposit that crosses the end of its session (the channel gone at
// the second the session ends) is "session ended", not a delivery failure — no
// failing state, hence no wake_failure incident; the message stays to deliver.

import (
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/v3fake"
)

func TestDepositCrossingSessionEndIsNotAFailure(t *testing.T) {
	call := v3fake.TimedCall(t, func(string, string, any, time.Duration, int64) (any, error) { return pyjson.New(), nil })
	for _, c := range []struct {
		name    string
		err     error
		failing bool
	}{
		{"session ended", contract.NewSessionEndedRefusal("session ended: socket s gone"), false},
		{"real failure", contract.NewFailure("socket s : ConnectionRefusedError"), true},
	} {
		l := NewDeliverer(call, []contract.Tool{&fakeTool{name: "claude-code"}}, fakeMachine{})
		f := &fakeDelivery{alive: true, err: c.err}
		s := &Served{SessionID: 62, Tool: "claude-code", Key: "k", Signal: contract.Signal{Access: "commande"},
			Delivery: f, seenThreads: map[string]bool{}, entries: map[string]string{}, backoff: 1}
		l.Deposit(s, []any{item(2690, 483, "lot 5")})
		if s.failingNow != c.failing {
			t.Errorf("%s: failing state %v, want %v", c.name, s.failingNow, c.failing)
		}
		if s.After != "" || len(s.entries) != 0 {
			t.Errorf("%s: the message is counted as dropped (after %q, entries %v)", c.name, s.After, s.entries)
		}
		if s.nextTry == 0 {
			t.Errorf("%s: no retry scheduled", c.name)
		}
	}
}
