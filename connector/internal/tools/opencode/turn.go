package opencode

// An OpenCode turn: `opencode run --format json --dir <repository> --auto
// [--session <ses_…>] [--model <provider/model>] [--variant <level>] <prompt>`,
// which writes one JSON event per line (measured on 1.19.6):
//
//	{"type":"step_start","sessionID":"ses_…","part":{…}}
//	{"type":"text","sessionID":"ses_…","part":{"text":"…"}}
//	{"type":"step_finish","sessionID":"ses_…","part":{"reason":"stop",
//	  "tokens":{"total":…,"input":…,"output":…,"reasoning":…,"cache":{"read":…,"write":…}},"cost":0}}
//	{"type":"error","sessionID":"ses_…","error":{"name":"APIError","data":{"message":"…","statusCode":429}}}
//
// One `step_*` pair per model call; a turn with tool calls has several. The
// session identifier is on every event, the first one included: the connector
// knows it as soon as the turn starts writing.
//
// `--auto` approves the permissions that are not explicitly denied: no screen
// answers them in `run` mode (the same full bypass as Claude Code, ZCode and
// cursor-agent). The binary is a native executable on every system (the npm
// package ships `opencode.exe`): no shell interprets the prompt.
//
// The turn process itself (bounded capture, output files, process tree, closed
// stdin) lives in the shared spine (tools/turnspine/process.go); this file keeps
// the command line and the reading of the JSON events.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/tools/turnspine"
)

// Turn: what a turn asks of the CLI.
type Turn struct {
	Invite     string
	Folder     string
	Resumption string   // the session to resume (`ses_…`); "": a new one
	Args       []string // those of the machine configuration (tools.opencode.args)
	// Model: that of the spawn, on each turn (`--model provider/model`); empty:
	// the CLI default.
	Model string
	// Variant: the reasoning level of the spawn (`--variant`); empty: the model's.
	Variant string
}

// placedOptions: set by the connector on each turn; found in the machine
// configuration, they are not passed a second time.
var placedOptions = []string{"--format", "--dir", "--auto", "--session", "-s", "--model", "-m", "--variant",
	"--continue", "-c", "--fork", "--attach", "--interactive", "-i"}

// variantRe: a reasoning level as OpenCode takes it (`high`, `max`, `minimal`).
var variantRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,19}$`)

// argsWithoutPlaced: the configuration, without the options the connector sets
// (and the value of those that take one).
func argsWithoutPlaced(args []string) []string {
	takesValue := map[string]bool{"--format": true, "--dir": true, "--session": true, "-s": true, "--model": true,
		"-m": true, "--variant": true, "--attach": true}
	var out []string
	for n := 0; n < len(args); n++ {
		a := args[n]
		name, _, equal := strings.Cut(a, "=")
		if slices.Contains(placedOptions, name) {
			if takesValue[name] && !equal {
				n++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// turnArgs: the CLI arguments; the prompt comes last.
func turnArgs(t Turn) []string {
	a := []string{"run", "--format", "json", "--print-logs", "--log-level", "ERROR", "--dir", t.Folder, "--auto"}
	if t.Resumption != "" {
		a = append(a, "--session", t.Resumption)
	}
	if t.Model != "" {
		a = append(a, "--model", t.Model)
	}
	if t.Variant != "" {
		a = append(a, "--variant", t.Variant)
	}
	a = append(a, argsWithoutPlaced(t.Args)...)
	return append(a, cleanPrompt(t.Invite))
}

// OpenCodeCommand (pure): the command line of a turn, or why it cannot go out.
func OpenCodeCommand(goos, bin string, t Turn) ([]string, error) {
	if t.Model != "" {
		if err := ModelAllowed(t.Model); err != nil {
			return nil, err
		}
	}
	if t.Variant != "" && !variantRe.MatchString(t.Variant) {
		return nil, fmt.Errorf("unreadable reasoning level %q for opencode", t.Variant)
	}
	if t.Resumption != "" && !SessionRe.MatchString(t.Resumption) {
		return nil, fmt.Errorf("unreadable opencode session %q", t.Resumption)
	}
	if n, max := promptSize(t.Invite, goos), maxPrompt(goos); n > max {
		return nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
			n, promptUnit(goos), max, goos)
	}
	return append([]string{bin}, turnArgs(t)...), nil
}

// stepTokens: the `tokens` of a step_finish event.
type stepTokens struct {
	Total     int64 `json:"total"`
	Input     int64 `json:"input"`
	Output    int64 `json:"output"`
	Reasoning int64 `json:"reasoning"`
	Cache     struct {
		Read  int64 `json:"read"`
		Write int64 `json:"write"`
	} `json:"cache"`
}

// event: one line of `--format json`.
type event struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Part      struct {
		Type   string      `json:"type"`
		Text   string      `json:"text"`
		Reason string      `json:"reason"`
		Tokens *stepTokens `json:"tokens"`
	} `json:"part"`
	Error *struct {
		Name string `json:"name"`
		Data struct {
			Message         string            `json:"message"`
			StatusCode      int               `json:"statusCode"`
			ResponseHeaders map[string]string `json:"responseHeaders"`
		} `json:"data"`
	} `json:"error"`
}

// Result: what a turn's output says.
type Result struct {
	Session string // the OpenCode session (`ses_…`), "" if none was read
	Text    string // the text of the last step
	Steps   int    // finished steps (model calls)
	// Usage: the tokens of the finished steps, summed; Context: the size of the
	// context after the last step (its total), 0 if unknown.
	Usage   turnUsage
	Context int64
	// ErrMessage, ErrStatus, RetryAfter: the error event, if any.
	ErrMessage string
	ErrStatus  int
	RetryAfter time.Duration
}

// turnUsage: tokens summed over the steps of a turn.
type turnUsage struct {
	Input, Output, CacheRead, CacheWrite, Requests int64
}

// ParseOutput (pure): the events of a turn's output, read line by line; lines
// that are not events are ignored (a cut first line, a log).
func ParseOutput(output string) Result {
	var r Result
	var text []string
	for _, l := range strings.Split(output, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var e event
		if json.Unmarshal([]byte(l), &e) != nil || e.Type == "" {
			continue
		}
		if r.Session == "" && SessionRe.MatchString(e.SessionID) {
			r.Session = e.SessionID
		}
		switch e.Type {
		case "step_start":
			text = nil
		case "text":
			if s := strings.TrimSpace(e.Part.Text); s != "" {
				text = append(text, s)
			}
		case "step_finish":
			r.Steps++
			if t := e.Part.Tokens; t != nil {
				r.Usage.Input += t.Input
				r.Usage.Output += t.Output + t.Reasoning
				r.Usage.CacheRead += t.Cache.Read
				r.Usage.CacheWrite += t.Cache.Write
				r.Usage.Requests++
				total := t.Total
				if total <= 0 {
					total = t.Input + t.Output + t.Reasoning + t.Cache.Read + t.Cache.Write
				}
				if total > 0 {
					r.Context = total
				}
			}
		case "error":
			if e.Error != nil {
				r.ErrMessage = strings.TrimSpace(e.Error.Data.Message)
				if r.ErrMessage == "" {
					r.ErrMessage = e.Error.Name
				}
				r.ErrStatus = e.Error.Data.StatusCode
				r.RetryAfter = parseRetryAfterHeaders(e.Error.Data.ResponseHeaders, time.Now())
			}
		}
	}
	r.Text = strings.Join(text, "\n")
	return r
}

// Err: the failure of the turn, nil if it rendered. A turn renders when it
// finished at least one step without an error event.
func (r Result) Err() error {
	switch {
	case r.ErrMessage != "" && r.ErrStatus > 0:
		return fmt.Errorf("opencode: %s (HTTP %d)", summary(r.ErrMessage, "error"), r.ErrStatus)
	case r.ErrMessage != "":
		return fmt.Errorf("opencode: %s", summary(r.ErrMessage, "error"))
	case r.Steps == 0:
		return errors.New("opencode: no finished step in JSON output")
	}
	return nil
}

// RateLimited: the turn failed on a refusal of the provider for quota, credit
// or rate (HTTP 429 / 402, or the words of one).
func (r Result) RateLimited() bool {
	return r.ErrStatus == 429 || r.ErrStatus == 402 || (r.ErrMessage != "" && OutOfCreditSign(r.ErrMessage))
}

const (
	transientRetryBase       = 5 * time.Second
	transientRetryCap        = 10 * time.Minute
	transientRetryAfterLimit = 5 * time.Minute
)

// TransientUnavailable reports whether the turn failed due to a transient
// HTTP 502/503 gateway or service-unavailable error (for example a local
// server warming up or temporarily overloaded), distinct from 429 daily pauses.
func (r Result) TransientUnavailable() bool {
	if r.RateLimited() {
		return false
	}
	if r.ErrStatus == http.StatusBadGateway || r.ErrStatus == http.StatusServiceUnavailable {
		return true
	}
	s := strings.ToLower(r.ErrMessage)
	for _, m := range []string{
		"http 503", "status 503", "status: 503", "code 503", "error 503",
		"http 502", "status 502", "status: 502", "code 502", "error 502",
		"service unavailable", "bad gateway", "model is loading", "loading model",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// RetryDelay returns the backoff duration before retrying a failed turn.
// Transient 502/503 responses start with a short backoff honoring Retry-After
// (5s, 10s, 20s, 40s...) and escalate up to 10 min on sustained outages so a
// down upstream is not hammered every minute, distinct from daily 429 pauses.
// The shared queue computes the same progressions from the retry facts the turn
// carries (turnspine.backoff).
func (r Result) RetryDelay(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	if r.TransientUnavailable() {
		if r.RetryAfter > 0 {
			return min(r.RetryAfter, transientRetryAfterLimit)
		}
		d := transientRetryBase << min(failures-1, 7)
		return min(d, transientRetryCap)
	}
	d := 30 * time.Second << min(failures-1, 5)
	return min(d, 10*time.Minute)
}

func parseRetryAfterHeaders(headers map[string]string, now time.Time) time.Duration {
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "retry-after") {
			return parseRetryAfterValue(v, now)
		}
	}
	return 0
}

func parseRetryAfterValue(value string, now time.Time) time.Duration {
	v := strings.TrimSpace(value)
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil {
		if s > 0 {
			return time.Duration(s) * time.Second
		}
		return 0
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// isBusyModel (pure): whether a lowercased error message describes a
// transiently busy or rate-limited upstream model rather than an exhausted
// account quota/credit.
func isBusyModel(s string) bool {
	for _, m := range []string{
		"upstream",
		"temporarily rate-limited",
		"temporarily rate limited",
		"temporarily unavailable",
		"model is busy",
		"model busy", "concurrent requests",
		"overloaded",
		"try again shortly",
		"retry shortly",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// DailyQuotaSpent: the refusal is the account's daily quota of free requests
// (OpenRouter: "Rate limit exceeded: free-models-per-day"), not a busy model.
func (r Result) DailyQuotaSpent() bool {
	if !r.RateLimited() {
		return false
	}
	s := strings.ToLower(r.ErrMessage)
	if isBusyModel(s) {
		return false
	}
	return strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily")
}

// QuotaWindow (pure): maps a quota or credit refusal to the Odea
// (window, resumed, report) reported via OnPlanExhausted. A busy model upstream
// is still excluded.
func (r Result) QuotaWindow(now time.Time) (window string, resumed time.Time, report bool) {
	if !r.RateLimited() {
		return "", time.Time{}, false
	}
	s := strings.ToLower(r.ErrMessage)
	if isBusyModel(s) || !planExhausted(s) {
		return "", time.Time{}, false
	}
	switch {
	case strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily"):
		return "jour", NextUTCMidnight(now), true
	case strings.Contains(s, "month") || strings.Contains(s, "budget") || strings.Contains(s, "credit") ||
		strings.Contains(s, "billing") || strings.Contains(s, "balance") || strings.Contains(s, "insufficient") ||
		strings.Contains(s, "key limit") || strings.Contains(s, "spending limit"):
		return "cycle", time.Time{}, true
	default:
		return "5h", time.Time{}, true
	}
}

// OutOfCreditSign (pure): does an error carry a sign of an exhausted quota,
// credit, or rate limit?
func OutOfCreditSign(s string) bool {
	s = strings.ToLower(s)
	for _, m := range []string{
		"rate-limited", "rate limit", "ratelimit",
		"quota exceeded", "insufficient_quota", "insufficient quota",
		"exceeded your current quota", "exceeded your quota",
		"insufficient credits", "insufficient credit", "out of credit", "credit balance",
		"key limit exceeded", "spending limit", "usage limit", "monthly limit",
		"too many requests", "http 429", "status 429", "status: 429", "code 429", "error 429",
		"free-models-per-day",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// summary: a short line, for a log or an action detail.
func summary(s, fallback string) string { return turnspine.Summary(s, fallback) }

// endErrors: the error output of a turn reduced to one line (the spine's, which
// also drops --print-logs log lines).
func endErrors(s string) string { return turnspine.EndErrors(s) }
