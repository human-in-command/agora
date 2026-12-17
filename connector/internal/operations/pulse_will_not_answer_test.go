package operations

import (
	"strings"
	"testing"
	"time"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// TestPulseWillNotAnswer: one state, its reason beside it (#895) — the pulse
// says why the session will not answer, and when it will again.
func TestPulseWillNotAnswer(t *testing.T) {
	before := Now
	Now = func() time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC) }
	defer func() { Now = before }()

	payload := pyjson.O("items", []any{
		pyjson.O("handle", "project-gemini@host", "sessions", []any{
			pyjson.O(
				"session_id", int64(4202),
				"code", "stby2",
				"state", "will_not_answer",
				"answer", pyjson.O("reason", "subscription_paused", "until", "2026-01-01T12:30:00Z"),
			),
			pyjson.O(
				"session_id", int64(4203),
				"code", "stby3",
				"state", "will_not_answer",
				"answer", pyjson.O("reason", "subscription_suspended"),
			),
		}),
	})
	g := NewOnes(func(method, path string, body any) (any, error) {
		return payload, nil
	}, &local.Identification{SessionID: 1}, nil)

	out, err := g.pulse(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"will not answer for now : its subscription is out of credit or paused, until ",
		"will not answer for now : its subscription is suspended by its owner",
	} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("pulse output misses %q:\n%s", want, out.Text)
		}
	}
}
