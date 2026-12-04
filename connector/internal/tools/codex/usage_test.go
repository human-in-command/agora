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
