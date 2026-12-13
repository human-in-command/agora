package codex

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

func msg(method, params string) Message {
	return Message{Method: method, Params: json.RawMessage(params)}
}

func TestContextFillFromTokenUsage(t *testing.T) {
	c := trialCodex(t, nil)
	s := &contract.LocalSession{Tool: Tool, Key: trialThread}
	if got, _ := c.ReadContext(s); got != nil {
		t.Fatalf("nothing known yet: %+v", got)
	}
	c.usage.Handle(msg("thread/tokenUsage/updated", `{"threadId":"`+trialThread+`","turnId":"t",
		"tokenUsage":{"last":{"totalTokens":50000},"total":{"totalTokens":120000},"modelContextWindow":200000}}`))
	got, _ := c.ReadContext(s)
	if got == nil || got.Used != 50000 || got.Max != 200000 || got.Nature != contract.NatureFill {
		t.Fatalf("context: %+v", got)
	}
	// A window the daemon does not state is not a measure.
	c.usage.Handle(msg("thread/tokenUsage/updated", `{"threadId":"other","tokenUsage":{"last":{"totalTokens":9},"modelContextWindow":null}}`))
	if got, _ := c.ReadContext(&contract.LocalSession{Key: "other"}); got != nil {
		t.Fatalf("no window: %+v", got)
	}
}

func TestUsageLimitIsReported(t *testing.T) {
	c := trialCodex(t, nil)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	c.usage.now = func() time.Time { return now }
	var provider, window, detail string
	var resume time.Time
	calls := 0
	c.OnPlanExhausted(func(p, w string, r time.Time, d string) { calls++; provider, window, resume, detail = p, w, r, d })

	reset := now.Add(3 * time.Hour).Unix()
	c.usage.Handle(msg("account/rateLimits/updated", `{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":`+
		json.Number(itoa(reset)).String()+`},"secondary":{"usedPercent":40,"windowDurationMins":10080}}}`))

	// A retried error, or one that is not a limit, is not reported.
	c.usage.Handle(msg("error", `{"threadId":"x","turnId":"t","willRetry":true,"error":{"message":"m","codexErrorInfo":"usageLimitExceeded"}}`))
	c.usage.Handle(msg("error", `{"threadId":"x","turnId":"t","willRetry":false,"error":{"message":"m","codexErrorInfo":"badRequest"}}`))
	c.usage.Handle(msg("error", `{"threadId":"x","turnId":"t","willRetry":false,"error":{"message":"m","codexErrorInfo":{"httpConnectionFailed":{}}}}`))
	if calls != 0 {
		t.Fatalf("reported %d times without a limit", calls)
	}

	c.usage.Handle(msg("error", `{"threadId":"x","turnId":"t","willRetry":false,"error":{"message":"You hit your usage limit","codexErrorInfo":"usageLimitExceeded"}}`))
	if calls != 1 || provider != "openai" || window != "5h" || !resume.Equal(time.Unix(reset, 0).UTC()) || detail == "" {
		t.Fatalf("calls=%d %q %q %v %q", calls, provider, window, resume, detail)
	}

	// Without a measured window: transient, retried soon.
	c2 := trialCodex(t, nil)
	c2.usage.now = func() time.Time { return now }
	c2.OnPlanExhausted(func(_, w string, r time.Time, _ string) { window, resume = w, r })
	c2.usage.Handle(msg("error", `{"threadId":"x","turnId":"t","willRetry":false,"error":{"message":"m","codexErrorInfo":"rateLimitExceeded"}}`))
	if window != "5h" || !resume.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("fallback: %q %v", window, resume)
	}

	// A weekly window spent: the week.
	long := int64(10080)
	r2 := now.Add(48 * time.Hour).Unix()
	if w, _ := QuotaWindow("usageLimitExceeded", []rateWindow{{UsedPercent: 100, DurationMin: &long, ResetsAt: &r2}}, now); w != "semaine" {
		t.Fatalf("weekly: %q", w)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestLaunchStartsMissingDaemon(t *testing.T) {
	c := trialCodex(t, nil)
	c.home = t.TempDir() // no socket there
	asked := 0
	c.startDaemon = func() error { asked++; return errors.New("boom") }
	_, err := c.readyDaemon()
	var r *contract.Refusal
	if !errors.As(err, &r) || asked != 1 {
		t.Fatalf("err=%v asked=%d", err, asked)
	}
}

func TestSessionQuotasFromRateLimits(t *testing.T) {
	c := trialCodex(t, nil)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	c.usage.now = func() time.Time { return now }

	// Without any notification yet: nothing measured.
	if got := c.ReadSessionQuotas(); got != nil {
		t.Fatalf("before notification: want nil, got %+v", got)
	}

	reset5h := now.Add(3 * time.Hour)
	resetWeek := now.Add(5 * 24 * time.Hour)
	c.usage.Handle(msg("account/rateLimits/updated", `{
		"rateLimits": {
			"planType": "plus",
			"primary": {"usedPercent": 25, "windowDurationMins": 300, "resetsAt": `+itoa(reset5h.Unix())+`},
			"secondary": {"usedPercent": 42.5, "windowDurationMins": 10080, "resetsAt": `+itoa(resetWeek.Unix())+`}
		}
	}`))

	got := c.ReadSessionQuotas()
	if got == nil || got.Plan != "plus" || got.Reliability != contract.Observed || len(got.Windows) != 2 {
		t.Fatalf("quotas: %+v", got)
	}
	w0 := got.Windows[0]
	if w0.Window != "5h" || w0.Utilization != 25 || w0.ResetAt != reset5h.Format(time.RFC3339) {
		t.Fatalf("primary window: %+v", w0)
	}
	w1 := got.Windows[1]
	if w1.Window != "week" || w1.Utilization != 42.5 || w1.ResetAt != resetWeek.Format(time.RFC3339) {
		t.Fatalf("secondary window: %+v", w1)
	}

	// Malformed or empty notifications do not overwrite the valid snapshot.
	c.usage.Handle(msg("account/rateLimits/updated", `not json`))
	c.usage.Handle(msg("account/rateLimits/updated", `{"rateLimits":{"primary":null,"secondary":null}}`))
	if again := c.ReadSessionQuotas(); again == nil || len(again.Windows) != 2 {
		t.Fatalf("after ignored notifications: %+v", again)
	}

	// At the exact freshness boundary: still valid.
	c.usage.now = func() time.Time { return now.Add(RateLimitFreshness) }
	if boundary := c.ReadSessionQuotas(); boundary == nil || len(boundary.Windows) != 2 {
		t.Fatalf("at freshness boundary: %+v", boundary)
	}

	// Past the freshness threshold: nothing measured instead of stale figures.
	c.usage.now = func() time.Time { return now.Add(RateLimitFreshness + time.Second) }
	if stale := c.ReadSessionQuotas(); stale != nil {
		t.Fatalf("stale quotas: want nil, got %+v", stale)
	}
}

func TestSessionQuotasResetAndWindowNames(t *testing.T) {
	c := trialCodex(t, nil)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	c.usage.now = func() time.Time { return now }

	// Primary already resets in 10 min; secondary resets in 2 days (no resetsAt on a second case).
	soonReset := now.Add(10 * time.Minute)
	laterReset := now.Add(48 * time.Hour)
	c.usage.Handle(msg("account/rateLimits/updated", `{
		"rateLimits": {
			"primary": {"usedPercent": 0, "windowDurationMins": 300, "resetsAt": `+itoa(soonReset.Unix())+`},
			"secondary": {"usedPercent": 60, "windowDurationMins": 1440, "resetsAt": `+itoa(laterReset.Unix())+`}
		}
	}`))

	// 0% used is a valid measurement.
	got := c.ReadSessionQuotas()
	if got == nil || len(got.Windows) != 2 || got.Windows[0].Utilization != 0 || got.Windows[1].Window != "day" {
		t.Fatalf("initial: %+v", got)
	}

	// Once primary's resetsAt has passed (still within RateLimitFreshness), only secondary remains.
	c.usage.now = func() time.Time { return soonReset }
	got = c.ReadSessionQuotas()
	if got == nil || len(got.Windows) != 1 || got.Windows[0].Window != "day" || got.Windows[0].Utilization != 60 {
		t.Fatalf("after primary reset: %+v", got)
	}

	// Missing resetsAt keeps empty ResetAt; missing duration uses fallback names.
	c.usage.now = func() time.Time { return now }
	c.usage.Handle(msg("account/rateLimits/updated", `{
		"rateLimits": {
			"primary": {"usedPercent": 15},
			"secondary": {"usedPercent": 50}
		}
	}`))
	got = c.ReadSessionQuotas()
	if got == nil || len(got.Windows) != 2 {
		t.Fatalf("fallback windows: %+v", got)
	}
	if got.Windows[0].Window != "5h" || got.Windows[0].ResetAt != "" || got.Windows[1].Window != "week" || got.Windows[1].ResetAt != "" {
		t.Fatalf("fallback names/reset: %+v", got.Windows)
	}
}

func TestWindowNameFromDuration(t *testing.T) {
	p := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		dur      *int64
		fallback string
		want     string
	}{
		{p(300), "5h", "5h"},
		{p(180), "5h", "3h"},
		{p(1440), "5h", "day"},
		{p(10080), "5h", "week"},
		{p(43200), "5h", "month"},
		{p(2880), "5h", "2d"},
		{p(45), "5h", "45m"},
		{nil, "week", "week"},
		{p(0), "", "5h"},
	} {
		if got := WindowNameFromDuration(tc.dur, tc.fallback); got != tc.want {
			t.Errorf("WindowNameFromDuration(%v, %q) = %q, want %q", tc.dur, tc.fallback, got, tc.want)
		}
	}
}

func TestTokensFromTokenUsage(t *testing.T) {
	c := trialCodex(t, nil)
	s := &contract.LocalSession{Tool: Tool, Key: trialThread}
	if got, _ := c.ReadTokens(s); got != nil {
		t.Fatalf("nothing counted yet: %+v", got)
	}
	// The cumulated `total`, in contract terms (the recorded daemon shape):
	// input outside cache = 14400 - 1200.
	c.usage.Handle(msg("thread/tokenUsage/updated", `{"threadId":"`+trialThread+`","tokenUsage":{
		"total":{"totalTokens":14520,"inputTokens":14400,"cachedInputTokens":1200,"cacheWriteInputTokens":10,"outputTokens":120},
		"last":{"totalTokens":6030,"inputTokens":6000,"cachedInputTokens":500,"cacheWriteInputTokens":0,"outputTokens":30},
		"modelContextWindow":258400}}`))
	got, _ := c.ReadTokens(s)
	want := contract.Tokens{Input: 13200, Output: 120, CacheRead: 1200, CacheWrite: 10}
	if got == nil || *got != want || got.WithRequests {
		t.Fatalf("tokens: got %+v want %+v", got, want)
	}
	if c.ReadTokensCondition(s) != "" {
		t.Fatal("the token read holds")
	}

	// A following total replaces (it is cumulated by the daemon), counted
	// even without a stated window or totalTokens; a cached part larger than
	// the input clamps the outside part at zero.
	c.usage.Handle(msg("thread/tokenUsage/updated", `{"threadId":"`+trialThread+`","tokenUsage":{
		"total":{"inputTokens":100,"cachedInputTokens":130,"cacheWriteInputTokens":0,"outputTokens":5},
		"modelContextWindow":null}}`))
	got, _ = c.ReadTokens(s)
	want = contract.Tokens{Input: 0, Output: 5, CacheRead: 130}
	if got == nil || *got != want {
		t.Fatalf("tokens after a total without window: got %+v want %+v", got, want)
	}

	// No cumulated total: the last requests add up.
	c2 := trialCodex(t, nil)
	c2.usage.Handle(msg("thread/tokenUsage/updated", `{"threadId":"`+trialThread+`","tokenUsage":{"last":{"totalTokens":100,"inputTokens":90,"cachedInputTokens":10,"outputTokens":10}}}`))
	c2.usage.Handle(msg("thread/tokenUsage/updated", `{"threadId":"`+trialThread+`","tokenUsage":{"last":{"totalTokens":50,"inputTokens":40,"cachedInputTokens":5,"cacheWriteInputTokens":2,"outputTokens":3}}}`))
	got, _ = c2.ReadTokens(s)
	want = contract.Tokens{Input: 115, Output: 13, CacheRead: 15, CacheWrite: 2}
	if got == nil || *got != want {
		t.Fatalf("tokens added up from last: got %+v want %+v", got, want)
	}
}
