package contract

import (
	"strings"
	"testing"
	"time"
)

func TestJournalCauseIsShort(t *testing.T) {
	const said = "the blue notebook"
	for cause, want := range map[string]string{
		"Authentication required. " + said:                     "sign-in needed (",
		"Login reached its time limit " + said:                 "sign-in needed (",
		"grok: rate limit " + said + " (HTTP 429)":             "quota or rate limit, HTTP 429 (",
		"dial tcp: lookup x: no such host " + said:             "network failure (",
		"context deadline exceeded " + said:                    "time limit reached (",
		"cursor-agent: no JSON result (" + said + ") (code 1)": "no result from the tool, code 1 (",
		"launch: systemd-run: Failed to connect to bus: Connection refused (code 1)": "systemd-run failure, code 1 (",
		// Negative: a bus failure without systemd-run in the line can come
		// from another tool — it stays a network failure.
		"tool: Failed to connect to bus: Connection refused (code 1)": "network failure, code 1 (",
		"dial tcp: connect: connection refused (code 1)":              "network failure, code 1 (",
		said: "unrecognized error (error of 17 characters",
	} {
		got := JournalCause(cause)
		if !strings.HasPrefix(got, want) {
			t.Errorf("%q: %q, want %q…", cause, got, want)
		}
		if strings.Contains(got, said) {
			t.Errorf("%q: too long: %q", cause, got)
		}
	}
}

func TestJournalReplyGivesLengthAndDuration(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 1, 30, 0, time.UTC)
	for _, x := range []struct{ text, since, want string }{
		{"été", "2026-01-01T12:00:00.000000Z", "reply of 3 characters in 1m30s"},
		{"pong", "", "reply of 4 characters"},
		{" \n", "2026-01-01T12:01:00.000000Z", "no text in 30s"},
	} {
		if got := JournalReply(x.text, x.since, now); got != x.want {
			t.Errorf("%q since %q: %q, want %q", x.text, x.since, got, x.want)
		}
	}
}
