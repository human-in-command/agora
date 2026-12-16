package opencode

import (
	"testing"
	"time"
)

func TestTurnSilent(t *testing.T) {
	if !turnSilent(0, turnSilenceMax) {
		t.Fatal("nothing written after the delay: the turn is stuck")
	}
	if turnSilent(0, turnSilenceMax-time.Second) || turnSilent(1, 5*time.Hour) {
		t.Fatal("a young turn, or one that wrote, is never cut")
	}
}

// Lines measured on OpenCode 1.19.6 (`--print-logs --log-level ERROR`), shortened.
func logLine(small, message string) string {
	return `timestamp=2026-01-01T00:00:00.000Z level=ERROR run=1 message="stream error" providerID=p modelID=m small=` +
		small + ` agent=build error.error="` + message + `"`
}

func TestRefusalLine(t *testing.T) {
	for _, tc := range []struct {
		line   string
		status int // 0: not a refusal
	}{
		{logLine("false", "AI_APICallError: Free usage limit reached. Subscribe to keep going"), 429},
		{logLine("false", "AI_APICallError: Key limit exceeded (total limit)."), 429},
		{logLine("false", "AI_APICallError: Not Found"), 404},
		{logLine("false", "AI_APICallError: m is temporarily rate-limited upstream. Please retry shortly"), 0},
		{logLine("false", "AI_APICallError: Upstream request failed: Model is unavailable."), 0},
		{logLine("true", "AI_APICallError: Free usage limit reached."), 0},
		{`level=ERROR message="tool failed" error.error="rate limit"`, 0},
	} {
		reason, stop := refusalLine(tc.line)
		if stop != (tc.status != 0) {
			t.Fatalf("%s: stop = %v", tc.line, stop)
		}
		if !stop {
			continue
		}
		r := ParseOutput(stopEvent(reason))
		if r.ErrStatus != tc.status || r.Err() == nil || retryAfterFailure(r, 1) != stoppedTurnRetry {
			t.Fatalf("%s: %+v", tc.line, r)
		}
	}
}

func TestSilentStopSetsTheSubscriptionAside(t *testing.T) {
	r := ParseOutput(stopEvent(silentTurnMessage))
	if !r.RateLimited() || r.Err() == nil {
		t.Fatalf("the stop must read as an exhausted subscription: %+v", r)
	}
	if _, _, report := r.QuotaWindow(time.Now()); !report {
		t.Fatal("the subscription must be set aside")
	}
}
