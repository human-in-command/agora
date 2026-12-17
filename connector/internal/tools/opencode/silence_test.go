package opencode

import (
	"testing"
	"time"

	"agora/connector/internal/tools/turnspine"
	"agora/connector/internal/turnwatch"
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
	a := newTestAgent()
	for _, tc := range []struct {
		line    string
		verdict turnwatch.Verdict
		status  int // of a stop
	}{
		{logLine("false", "AI_APICallError: Free usage limit reached. Subscribe to keep going"), turnwatch.Stop, 429},
		{logLine("false", "AI_APICallError: Key limit exceeded (total limit)."), turnwatch.Stop, 429},
		{logLine("false", "AI_APICallError: Not Found"), turnwatch.Stop, 404}, // the model endpoint's bare 404

		{logLine("false", "AI_APICallError: Not Found: The requested model demo/some-1.1:free does not exist (HTTP 404)"), turnwatch.Stop, 404},
		{logLine("false", "AI_APICallError: Too Many Requests"), turnwatch.Refused, 0},
		{logLine("false", "AI_APICallError: Rate limit reached, retry in 20s"), turnwatch.Refused, 0},
		{logLine("false", "AI_APICallError: m is temporarily rate-limited upstream. Please retry shortly"), turnwatch.Ignore, 0},
		{logLine("false", "AI_APICallError: Upstream request failed: Model is unavailable."), turnwatch.Ignore, 0},
		{logLine("true", "AI_APICallError: Free usage limit reached."), turnwatch.Ignore, 0},
		{`level=ERROR message="tool failed" error.error="rate limit"`, turnwatch.Ignore, 0},
	} {
		reason, verdict := refusalLine(tc.line)
		if verdict != tc.verdict {
			t.Fatalf("%s: verdict = %v", tc.line, verdict)
		}
		if verdict != turnwatch.Stop {
			continue
		}
		r := ParseOutput(stopEvent(reason))
		f := a.collectFacts(nil, stopEvent(reason), "")
		if r.ErrStatus != tc.status || r.Err() == nil || f.Outcome != "error" || f.RetryAfter != stoppedTurnRetry {
			t.Fatalf("%s: %+v / facts %+v", tc.line, r, f)
		}
	}
}

func TestLogLinesStayOutOfTheFailureText(t *testing.T) {
	errs := logLine("false", "boom") + "\nError: the cause\n" + logLine("false", "boom")
	if got := turnspine.EndErrors(errs); got != "Error: the cause" {
		t.Fatalf("EndErrors = %q", got)
	}
}

func TestSilentStopSetsTheSubscriptionAside(t *testing.T) {
	r := ParseOutput(stopEvent(silentTurnMessage))
	if !r.RateLimited() || r.Err() == nil {
		t.Fatalf("the stop must read as an exhausted subscription: %+v", r)
	}
	if _, _, _, _, report := quotaReport(nil, r.RateLimited(), r.ErrMessage, time.Now()); !report {
		t.Fatal("the subscription must be set aside")
	}
}

func TestOnlyAnExhaustedPlanIsReported(t *testing.T) {
	for message, want := range map[string]bool{
		"Provider returned error": false,
		"Your organization reached its limit of concurrent requests. It scales with your balance": false,
		"Free usage limit reached. Subscribe to keep going":                                       true,
		"Rate limit exceeded: free-models-per-day-high-balance":                                   true,
	} {
		r := Result{ErrMessage: message, ErrStatus: 429}
		if _, _, _, _, report := quotaReport(nil, r.RateLimited(), r.ErrMessage, time.Now()); report != want {
			t.Fatalf("%q: report = %v", message, report)
		}
	}
}
