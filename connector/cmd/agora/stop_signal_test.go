package main

import (
	"strings"
	"testing"

	"agora/connector/internal/connector"
	"agora/connector/internal/pyjson"
)

// The "stop" signal is written and read with the same keys, on any system
// (the two senders live in a Windows-only file, the reader is common). They
// diverged once: the senders kept the French key when the reader took the
// English one, every stop on request was refused as an unreadable version,
// and the connector in place was terminated instead of stopping on request.
func TestStopSignalPayloadRoundTrip(t *testing.T) {
	payload := stopPayload("0.2.0")
	if payload["for"] != "0.2.0" || payload["pour"] != "0.2.0" || len(payload) != 2 {
		t.Fatalf("the payload is %v", payload)
	}
	if purpose := stopPurpose(payload); purpose != "0.2.0" {
		t.Fatalf("the purpose read is %q", purpose)
	}
	// An older sender, and "for" wins over "pour".
	for _, c := range []struct {
		sig  any
		want string
	}{
		{map[string]any{"pour": "0.1.0"}, "0.1.0"}, // an older sender
		{map[string]any{"for": "0.2.0", "pour": "0.1.0"}, "0.2.0"},
		{map[string]any{"autre": "0.2.0"}, ""},
		{nil, ""},
	} {
		if purpose := stopPurpose(c.sig); purpose != c.want {
			t.Errorf("%v: the purpose read is %q, %q expected", c.sig, purpose, c.want)
		}
	}
	h := shutdownSignal(&connector.Connector{}, func(string) {})
	// The answer says the purpose it read (the binary's own version may not
	// be a number, as in a test: the answer is then a refusal, which says
	// the purpose all the same).
	for _, sig := range []any{stopPayload("9.9.9"), map[string]any{"pour": "9.9.9"}} {
		rep, err := h(sig, 0, false)
		if err != nil || !strings.Contains(pyjson.Str(rep.Get("output")), "9.9.9") {
			t.Errorf("%v: the purpose read is not said: %s %v", sig, pyjson.Dumps(rep, -1), err)
		}
	}
	rep, err := h(map[string]any{"autre": "9.9.9"}, 0, false)
	if err != nil || strings.Contains(pyjson.Str(rep.Get("output")), "9.9.9") {
		t.Errorf("a purpose is read without a known key: %s %v", pyjson.Dumps(rep, -1), err)
	}
}
