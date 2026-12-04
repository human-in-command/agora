package codex

// What the daemon's notifications say about a spawned or delivered session,
// read without any request (they arrive for every thread of the daemon):
//
//   - thread/tokenUsage/updated {threadId, tokenUsage{last, modelContextWindow}}:
//     the fill of the context window, as of the last model request;
//   - account/rateLimits/updated {rateLimits{primary, secondary}}: the rolling
//     windows of the plan (`usedPercent`, `windowDurationMins`, `resetsAt`),
//     kept to date a refusal;
//   - error {threadId, error{codexErrorInfo}, willRetry:false}: a turn that
//     ended on a usage or rate limit is reported at once to Agora.

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
)

// Provider: the account a Codex session is served by.
const Provider = "openai"

type contextFill struct {
	used, max int64
	at        string
}

type rateWindow struct {
	UsedPercent int64  `json:"usedPercent"`
	DurationMin *int64 `json:"windowDurationMins"`
	ResetsAt    *int64 `json:"resetsAt"`
}

type usageTracker struct {
	mu      sync.Mutex
	fills   map[string]contextFill
	windows []rateWindow
	onPlan  func(provider, window string, resume time.Time, detail string)
	now     func() time.Time
}

func newUsageTracker() *usageTracker {
	return &usageTracker{fills: map[string]contextFill{}, now: time.Now}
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
				Last struct {
					TotalTokens int64 `json:"totalTokens"`
				} `json:"last"`
				Window *int64 `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.ThreadID == "" || p.TokenUsage.Window == nil || *p.TokenUsage.Window <= 0 {
			return
		}
		u.mu.Lock()
		u.fills[p.ThreadID] = contextFill{used: p.TokenUsage.Last.TotalTokens, max: *p.TokenUsage.Window,
			at: u.now().UTC().Format(time.RFC3339)}
		u.mu.Unlock()
	case "account/rateLimits/updated":
		var p struct {
			RateLimits struct {
				Primary   *rateWindow `json:"primary"`
				Secondary *rateWindow `json:"secondary"`
			} `json:"rateLimits"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		var w []rateWindow
		for _, x := range []*rateWindow{p.RateLimits.Primary, p.RateLimits.Secondary} {
			if x != nil {
				w = append(w, *x)
			}
		}
		if len(w) > 0 {
			u.mu.Lock()
			u.windows = w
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

var _ contract.ReadsContext = (*Codex)(nil)
var _ contract.ReportsExhaustedPlan = (*Codex)(nil)
