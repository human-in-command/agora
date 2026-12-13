package codex

// What the daemon's notifications say about a spawned or delivered session,
// read without any request (they arrive for every thread of the daemon):
//
//   - thread/tokenUsage/updated {threadId, tokenUsage{last, total, modelContextWindow}}:
//     the fill of the context window, as of the last model request, and the
//     cumulated token counters of the thread (`total`: input outside cache,
//     output, cache read, cache written);
//   - account/rateLimits/updated {rateLimits{primary, secondary}}: the rolling
//     windows of the plan (`usedPercent`, `windowDurationMins`, `resetsAt`),
//     kept to date a refusal and to report the OpenAI plan quotas;
//   - error {threadId, error{codexErrorInfo}, willRetry:false}: a turn that
//     ended on a usage or rate limit is reported at once to Agora.

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
)

// Provider: the account a Codex session is served by.
const Provider = "openai"

// RateLimitFreshness is the maximum age of an `account/rateLimits/updated`
// notification still reported as a live quota reading. It exceeds the 15 min
// shared server cadence plus the 5 min connector loop so every session
// measurement reaches Agora, while stopping re-reports once Codex is idle so
// the server keeps the real measurement time instead of refreshing it with
// stale figures.
const RateLimitFreshness = 30 * time.Minute

type contextFill struct {
	used, max int64
	at        string
}

type rateWindow struct {
	UsedPercent float64 `json:"usedPercent"`
	DurationMin *int64  `json:"windowDurationMins"`
	ResetsAt    *int64  `json:"resetsAt"`
	fallback    string
}

type usageTracker struct {
	mu        sync.Mutex
	fills     map[string]contextFill
	tokens    map[string]contract.Tokens // cumulated counters per thread (ReadTokens)
	windows   []rateWindow
	windowsAt time.Time
	plan      string
	onPlan    func(provider, window string, resume time.Time, detail string)
	now       func() time.Time
}

func newUsageTracker() *usageTracker {
	return &usageTracker{fills: map[string]contextFill{}, tokens: map[string]contract.Tokens{}, now: time.Now}
}

// usageCounts: one `tokenUsage` counters object of the notification (`total`,
// cumulated, or `last`, the last model request).
type usageCounts struct {
	TotalTokens           int64 `json:"totalTokens"`
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
}

// tokensOf (pure): a counters object in contract terms — `inputTokens` counts
// every input token, cached included, so the input outside cache is what
// remains; a cached part larger than the input read clamps it at zero.
func tokensOf(u usageCounts) contract.Tokens {
	out := u.InputTokens - u.CachedInputTokens
	if out < 0 {
		out = 0
	}
	return contract.Tokens{Input: out, Output: u.OutputTokens, CacheRead: u.CachedInputTokens, CacheWrite: u.CacheWriteInputTokens}
}

// OnPlanExhausted: contract.ReportsExhaustedPlan.
func (c *Codex) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	c.usage.mu.Lock()
	c.usage.onPlan = fn
	c.usage.mu.Unlock()
}

// Handle: reads one daemon message (brief, never blocks on the network).
func (u *usageTracker) Handle(m Message) {
	switch m.Method {
	case "thread/tokenUsage/updated":
		var p struct {
			ThreadID   string `json:"threadId"`
			TokenUsage struct {
				Total  usageCounts `json:"total"`
				Last   usageCounts `json:"last"`
				Window *int64      `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.ThreadID == "" {
			return
		}
		u.mu.Lock()
		// The counters count even when the daemon states no window (the fill
		// below is the only reading that needs one).
		if t := tokensOf(p.TokenUsage.Total); t.Input+t.Output+t.CacheRead+t.CacheWrite > 0 {
			u.tokens[p.ThreadID] = t
		} else if t := tokensOf(p.TokenUsage.Last); t.Input+t.Output+t.CacheRead+t.CacheWrite > 0 {
			cur := u.tokens[p.ThreadID]
			cur.Input += t.Input
			cur.Output += t.Output
			cur.CacheRead += t.CacheRead
			cur.CacheWrite += t.CacheWrite
			u.tokens[p.ThreadID] = cur
		}
		if p.TokenUsage.Window != nil && *p.TokenUsage.Window > 0 {
			u.fills[p.ThreadID] = contextFill{used: p.TokenUsage.Last.TotalTokens, max: *p.TokenUsage.Window,
				at: u.now().UTC().Format(time.RFC3339)}
		}
		u.mu.Unlock()
	case "account/rateLimits/updated":
		var p struct {
			RateLimits struct {
				Primary   *rateWindow `json:"primary"`
				Secondary *rateWindow `json:"secondary"`
				PlanType  string      `json:"planType"`
			} `json:"rateLimits"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		var w []rateWindow
		if p.RateLimits.Primary != nil {
			x := *p.RateLimits.Primary
			x.fallback = "5h"
			w = append(w, x)
		}
		if p.RateLimits.Secondary != nil {
			x := *p.RateLimits.Secondary
			x.fallback = "week"
			w = append(w, x)
		}
		if len(w) > 0 {
			plan := strings.TrimSpace(p.RateLimits.PlanType)
			u.mu.Lock()
			u.windows = w
			u.windowsAt = u.now()
			if plan != "" {
				u.plan = plan
			}
			u.mu.Unlock()
		}
	case "error":
		var p struct {
			WillRetry bool `json:"willRetry"`
			Error     struct {
				Message string          `json:"message"`
				Info    json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.WillRetry {
			return
		}
		var kind string
		_ = json.Unmarshal(p.Error.Info, &kind) // the object variants are not limits
		if !limitKind(kind) {
			return
		}
		u.mu.Lock()
		cb, w := u.onPlan, append([]rateWindow(nil), u.windows...)
		now := u.now()
		u.mu.Unlock()
		if cb == nil {
			return
		}
		window, resume := QuotaWindow(kind, w, now)
		cb(Provider, window, resume, contract.Truncate("Codex : "+kind+" — "+strings.TrimSpace(p.Error.Message), 300))
	}
}

// limitKind: the refusals that say the plan is spent or throttled.
func limitKind(k string) bool {
	switch k {
	case "usageLimitExceeded", "rateLimitExceeded", "sessionBudgetExceeded",
		"apiKeySpendLimitExceeded", "projectSpendLimitExceeded", "organizationSpendLimitExceeded":
		return true
	}
	return false
}

// QuotaWindow (pure): the Agora window and the time it comes back, for a
// limit refusal. The spent rolling window (>= 100 %) wins; a short one is the
// `5h`, a longer one the `semaine`. Without a measure: `5h`, retried in 5 min.
func QuotaWindow(kind string, windows []rateWindow, now time.Time) (string, time.Time) {
	for _, w := range windows {
		if w.UsedPercent < 100 || w.ResetsAt == nil {
			continue
		}
		name := "5h"
		if w.DurationMin != nil && *w.DurationMin > 24*60 {
			name = "semaine"
		}
		return name, time.Unix(*w.ResetsAt, 0).UTC()
	}
	return "5h", now.Add(5 * time.Minute)
}

// WindowNameFromDuration (pure): maps a rolling window duration in minutes
// to an Agora quota window name (`5h`, `day`, `week`, `month`, or `<N>h` /
// `<N>d` / `<N>m`). Falls back to `fallback` (`"5h"` if empty) when the
// duration is absent or non-positive.
func WindowNameFromDuration(durationMin *int64, fallback string) string {
	if durationMin == nil || *durationMin <= 0 {
		if fallback != "" {
			return fallback
		}
		return "5h"
	}
	d := *durationMin
	switch {
	case d == 7*24*60:
		return "week"
	case d == 24*60:
		return "day"
	case d >= 28*24*60 && d <= 31*24*60:
		return "month"
	case d%(24*60) == 0:
		return fmt.Sprintf("%dd", d/(24*60))
	case d%60 == 0:
		return fmt.Sprintf("%dh", d/60)
	default:
		return fmt.Sprintf("%dm", d)
	}
}

// RateLimitWindows (pure): converts the latest `account/rateLimits/updated`
// snapshot into Agora quota windows. Returns nil when no measurement was
// recorded, when it is older than RateLimitFreshness, or when every window has
// already reset or is invalid.
func RateLimitWindows(windows []rateWindow, measuredAt, now time.Time) []contract.Window {
	if len(windows) == 0 || measuredAt.IsZero() || now.Sub(measuredAt) > RateLimitFreshness {
		return nil
	}
	var out []contract.Window
	seen := make(map[string]bool, len(windows))
	for _, w := range windows {
		if w.UsedPercent < 0 {
			continue
		}
		util := w.UsedPercent
		if util > 100 {
			util = 100
		}
		resetAt := ""
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			rt := time.Unix(*w.ResetsAt, 0).UTC()
			if !now.Before(rt) {
				continue
			}
			resetAt = rt.Format(time.RFC3339)
		}
		name := WindowNameFromDuration(w.DurationMin, w.fallback)
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, contract.Window{
			Window:      name,
			Utilization: util,
			ResetAt:     resetAt,
		})
	}
	return out
}

// ReadSessionQuotas: contract.SessionQuotas — the OpenAI plan's rolling
// windows from the last recent `account/rateLimits/updated` notification, or
// nil when no recent measurement is held.
func (c *Codex) ReadSessionQuotas() *contract.Quotas {
	c.usage.mu.Lock()
	w := append([]rateWindow(nil), c.usage.windows...)
	at := c.usage.windowsAt
	plan := c.usage.plan
	now := c.usage.now()
	c.usage.mu.Unlock()
	windows := RateLimitWindows(w, at, now)
	if len(windows) == 0 {
		return nil
	}
	return &contract.Quotas{
		Windows:     windows,
		Plan:        plan,
		Reliability: contract.Observed,
	}
}

// ReadContext: contract.ReadsContext — the fill of the last model request;
// nil while the daemon has said nothing about this thread.
func (c *Codex) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	c.usage.mu.Lock()
	f, ok := c.usage.fills[s.Key]
	c.usage.mu.Unlock()
	if !ok {
		return nil, nil
	}
	return &contract.Context{Used: f.used, Max: f.max, At: f.at, Nature: contract.NatureFill}, nil
}

// ReadContextCondition: contract.ReadsContext.
func (c *Codex) ReadContextCondition(*contract.LocalSession) string { return "" }

// ReadTokens: contract.ReadsTokens — the counters the daemon reports for the
// thread (`thread/tokenUsage/updated`, its cumulated `total`; `last` is added
// up when a daemon states no total). Nil while the daemon has said nothing
// about this thread. The daemon does not count the model requests.
func (c *Codex) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	c.usage.mu.Lock()
	defer c.usage.mu.Unlock()
	t, ok := c.usage.tokens[s.Key]
	if !ok {
		return nil, nil
	}
	return &t, nil
}

// ReadTokensCondition: contract.ReadsTokens.
func (c *Codex) ReadTokensCondition(*contract.LocalSession) string { return "" }

var _ contract.ReadsContext = (*Codex)(nil)
var _ contract.ReadsTokens = (*Codex)(nil)
var _ contract.ReportsExhaustedPlan = (*Codex)(nil)
var _ contract.SessionQuotas = (*Codex)(nil)
