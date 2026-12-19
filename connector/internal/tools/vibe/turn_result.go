package vibe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// turnUsage: tokens summed over the calls of one turn.
type turnUsage struct {
	Input, Output, CacheRead, Requests int64
}

// Result: combined result of a Vibe turn (stdout stream + export.json + meta.json).
type Result struct {
	Session    string
	Model      string
	Text       string
	Steps      int
	Usage      turnUsage
	Context    int64
	Cost       float64
	Outcome    string
	StopReason string
	ErrMessage string
	ErrCode    string
	ErrStatus  int
	MessageIDs []string
}

type streamMessage struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	MessageID string `json:"message_id"`
}

// ParseOutput (pure): parses `--output streaming` (NDJSON of LLMMessage) or
// `--output json` (JSON array of LLMMessage). Non-JSON lines are ignored.
func ParseOutput(output string) Result {
	var r Result
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return r
	}
	var msgs []streamMessage
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &msgs); err != nil {
			msgs = nil
		}
	}
	if len(msgs) == 0 {
		for _, l := range strings.Split(output, "\n") {
			l = strings.TrimSpace(l)
			if !strings.HasPrefix(l, "{") {
				continue
			}
			var m streamMessage
			if json.Unmarshal([]byte(l), &m) != nil || m.Role == "" {
				continue
			}
			msgs = append(msgs, m)
		}
	}
	seenID := map[string]bool{}
	var lastText string
	for _, m := range msgs {
		if m.MessageID != "" && !seenID[m.MessageID] {
			seenID[m.MessageID] = true
			r.MessageIDs = append(r.MessageIDs, m.MessageID)
		}
		if m.Role == "assistant" {
			r.Steps++
			if s := strings.TrimSpace(m.Content); s != "" {
				lastText = s
			}
		}
	}
	r.Text = lastText
	return r
}

// exportUsage: the `usage` object of `export.json`.
type exportUsage struct {
	InputTokens       int64 `json:"input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
	CachedInputTokens int64 `json:"cached_input_tokens"`
	TotalTokens       int64 `json:"total_tokens"`
}

// applyTo: the cached part of the input is inside InputTokens; the context is only
// read from a single-step turn.
func (u *exportUsage) applyTo(r *Result) {
	r.Usage.Input = max(u.InputTokens-u.CachedInputTokens, 0)
	r.Usage.Output = u.OutputTokens
	r.Usage.CacheRead = u.CachedInputTokens
	if r.Steps > 0 {
		r.Usage.Requests = int64(r.Steps)
	} else if u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0 {
		r.Usage.Requests = 1
	}
	if r.Steps == 1 {
		tot := u.TotalTokens
		if tot <= 0 {
			tot = u.InputTokens + u.OutputTokens
		}
		if tot > 0 {
			r.Context = tot
		}
	}
}

// exportStats: the `stats` object of `export.json`.
type exportStats struct {
	Steps                    int     `json:"steps"`
	SessionPromptTokens      int64   `json:"session_prompt_tokens"`
	SessionCompletionTokens  int64   `json:"session_completion_tokens"`
	ContextTokens            int64   `json:"context_tokens"`
	LastTurnPromptTokens     int64   `json:"last_turn_prompt_tokens"`
	LastTurnCompletionTokens int64   `json:"last_turn_completion_tokens"`
	SessionCost              float64 `json:"session_cost"`
}

// applyTo: fills what `usage` did not give; noUsage tells the document had no usage.
func (s *exportStats) applyTo(r *Result, noUsage bool) {
	if r.Steps == 0 && s.Steps > 0 {
		r.Steps = s.Steps
	}
	if noUsage && s.SessionPromptTokens > 0 {
		r.Usage.Input = s.SessionPromptTokens
	}
	if r.Usage.Output == 0 && s.SessionCompletionTokens > 0 {
		r.Usage.Output = s.SessionCompletionTokens
	}
	if r.Usage.Requests == 0 && s.Steps > 0 {
		r.Usage.Requests = int64(s.Steps)
	}
	if r.Cost == 0 && s.SessionCost > 0 {
		r.Cost = s.SessionCost
	}
	if s.ContextTokens > 0 {
		r.Context = s.ContextTokens
	} else if s.LastTurnPromptTokens+s.LastTurnCompletionTokens > 0 {
		r.Context = s.LastTurnPromptTokens + s.LastTurnCompletionTokens
	}
}

// ParseExportJSON (pure): parses Vibe 3.x `export.json` written into `--output-dir`.
func ParseExportJSON(raw []byte) Result {
	var doc struct {
		Outcome    string          `json:"outcome"`
		ExitCode   int             `json:"exit_code"`
		StopReason json.RawMessage `json:"stop_reason"`
		SessionID  string          `json:"session_id"`
		Steps      *int            `json:"steps"`
		CostUSD    float64         `json:"cost_usd"`
		Error      *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Usage  *exportUsage `json:"usage"`
		Stats  *exportStats `json:"stats"`
		Config *struct {
			ActiveModel string `json:"active_model"`
		} `json:"config"`
	}
	var r Result
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &doc) != nil {
		return r
	}
	if SessionRe.MatchString(strings.TrimSpace(doc.SessionID)) {
		r.Session = strings.TrimSpace(doc.SessionID)
	}
	r.Outcome = strings.TrimSpace(doc.Outcome)
	if len(doc.StopReason) > 0 && string(doc.StopReason) != "null" {
		var s string
		if json.Unmarshal(doc.StopReason, &s) == nil {
			r.StopReason = strings.TrimSpace(s)
		} else {
			r.StopReason = strings.TrimSpace(string(doc.StopReason))
		}
	}
	if doc.Error != nil {
		r.ErrMessage = strings.TrimSpace(doc.Error.Message)
		r.ErrCode = strings.TrimSpace(doc.Error.Code)
	}
	if doc.Steps != nil && *doc.Steps > 0 {
		r.Steps = *doc.Steps
	}
	if doc.CostUSD > 0 {
		r.Cost = doc.CostUSD
	}
	if doc.Config != nil {
		r.Model = strings.TrimSpace(doc.Config.ActiveModel)
	}
	if u := doc.Usage; u != nil {
		u.applyTo(&r)
	}
	if st := doc.Stats; st != nil {
		st.applyTo(&r, doc.Usage == nil)
	}
	return r
}

// ParseSessionMeta (pure): parses Vibe's `meta.json` (in `<output-dir>/session/meta.json`
// or `$VIBE_HOME/logs/session/<dir>/meta.json`).
func ParseSessionMeta(raw []byte) Result {
	var doc struct {
		SessionID string `json:"session_id"`
		Config    *struct {
			ActiveModel string `json:"active_model"`
		} `json:"config"`
		Stats *struct {
			Steps                    int     `json:"steps"`
			SessionPromptTokens      int64   `json:"session_prompt_tokens"`
			SessionCompletionTokens  int64   `json:"session_completion_tokens"`
			ContextTokens            int64   `json:"context_tokens"`
			LastTurnPromptTokens     int64   `json:"last_turn_prompt_tokens"`
			LastTurnCompletionTokens int64   `json:"last_turn_completion_tokens"`
			SessionCost              float64 `json:"session_cost"`
		} `json:"stats"`
	}
	var r Result
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &doc) != nil {
		return r
	}
	if SessionRe.MatchString(strings.TrimSpace(doc.SessionID)) {
		r.Session = strings.TrimSpace(doc.SessionID)
	}
	if doc.Config != nil {
		r.Model = strings.TrimSpace(doc.Config.ActiveModel)
	}
	if s := doc.Stats; s != nil {
		r.Steps = s.Steps
		r.Usage.Input = s.SessionPromptTokens
		r.Usage.Output = s.SessionCompletionTokens
		if s.Steps > 0 {
			r.Usage.Requests = int64(s.Steps)
		}
		r.Cost = s.SessionCost
		if s.ContextTokens > 0 {
			r.Context = s.ContextTokens
		} else if s.LastTurnPromptTokens+s.LastTurnCompletionTokens > 0 {
			r.Context = s.LastTurnPromptTokens + s.LastTurnCompletionTokens
		} else if s.Steps == 1 && s.SessionPromptTokens+s.SessionCompletionTokens > 0 {
			r.Context = s.SessionPromptTokens + s.SessionCompletionTokens
		}
	}
	return r
}

// MergeResults (pure): combines stdout messages, 3.x `export.json`, session
// `meta.json`, stderr, and process exit error into one turn Result.
func MergeResults(streamRes, exportRes, metaRes Result, errs string, exitErr error) Result {
	r := streamRes
	// Session ID: export.json > meta.json > stream.
	if exportRes.Session != "" {
		r.Session = exportRes.Session
	} else if metaRes.Session != "" {
		r.Session = metaRes.Session
	}
	// Model: export.json > meta.json.
	if exportRes.Model != "" {
		r.Model = exportRes.Model
	} else if metaRes.Model != "" {
		r.Model = metaRes.Model
	}
	// Steps: export.json > meta.json > stream.
	if exportRes.Steps > 0 {
		r.Steps = exportRes.Steps
	} else if metaRes.Steps > 0 {
		r.Steps = metaRes.Steps
	}
	mergeUsage(&r, exportRes, metaRes)
	// Context fill level: meta.json's `stats.context_tokens` is exact even on
	// multi-step turns; fall back to export.json.
	if metaRes.Context > 0 {
		r.Context = metaRes.Context
	} else if exportRes.Context > 0 {
		r.Context = exportRes.Context
	}
	if exportRes.Cost > 0 {
		r.Cost = exportRes.Cost
	} else if metaRes.Cost > 0 {
		r.Cost = metaRes.Cost
	}
	r.Outcome = exportRes.Outcome
	r.StopReason = exportRes.StopReason
	r.ErrMessage = exportRes.ErrMessage
	r.ErrCode = exportRes.ErrCode

	mergeEndError(&r, errs, exitErr)
	// Kept as a last resort: the export gives only a message and a code (read as such
	// in RateLimited); a turn cut by the limit may name "429" nowhere else, in free text.
	if r.ErrStatus == 0 && (strings.Contains(r.ErrMessage, "429") || strings.Contains(errs, "429")) {
		r.ErrStatus = 429
	}
	return r
}

// mergeUsage: the usage of the turn, from the best source available.
func mergeUsage(r *Result, exportRes, metaRes Result) {
	// Usage: export.json (single-run exact, includes cache read) > meta.json.
	if exportRes.Usage.Input > 0 || exportRes.Usage.Output > 0 || exportRes.Usage.CacheRead > 0 {
		r.Usage = exportRes.Usage
		if r.Usage.Requests == 0 && r.Steps > 0 {
			r.Usage.Requests = int64(r.Steps)
		}
	} else if metaRes.Usage.Input > 0 || metaRes.Usage.Output > 0 {
		r.Usage = metaRes.Usage
	}
}

// mergeEndError: the error message of a turn that did not finish, from stderr or the
// exit error when export.json did not report one.
func mergeEndError(r *Result, errs string, exitErr error) {
	// Error detection when export.json reported a non-finished outcome or was absent.
	if r.Outcome != "" && r.Outcome != "finished" && r.ErrMessage == "" {
		if f := endErrors(errs); f != "" {
			r.ErrMessage = f
		} else {
			r.ErrMessage = r.Outcome
		}
	} else if r.Outcome == "" && exitErr != nil && !errors.Is(exitErr, errProcessExited) {
		if r.ErrMessage == "" {
			if f := endErrors(errs); f != "" {
				r.ErrMessage = f
			} else {
				r.ErrMessage = exitCode(exitErr)
			}
		}
	}
}

// Err: non-nil when the turn did not complete cleanly.
func (r Result) Err() error {
	if r.Outcome == "finished" {
		return nil
	}
	if r.Outcome != "" && r.Outcome != "finished" {
		if r.ErrMessage != "" {
			return fmt.Errorf("vibe (%s) : %s", r.Outcome, summary(r.ErrMessage, r.Outcome))
		}
		return fmt.Errorf("vibe: stopped %s", r.Outcome)
	}
	if r.ErrMessage != "" {
		return fmt.Errorf("vibe: %s", summary(r.ErrMessage, "error"))
	}
	if r.Steps == 0 && r.Text == "" {
		return errors.New("vibe: no assistant reply in JSON output")
	}
	return nil
}

// isLocalLimit: a turn stopped by Vibe's own CLI caps (`--max-price`,
// `--max-turns`, `--max-tokens`, `--time-limit`), NOT provider quota exhaustion.
func (r Result) isLocalLimit() bool {
	switch r.Outcome {
	case "price_limit", "turn_limit", "token_limit", "deadline", "terminated":
		return true
	}
	return false
}

// RateLimited: the turn failed on a Mistral HTTP 429 or quota/credit refusal.
func (r Result) RateLimited() bool {
	if r.isLocalLimit() {
		return false
	}
	if r.ErrStatus == 429 || r.ErrCode == "429" || r.ErrCode == "1300" || r.ErrCode == "rate_limit" {
		return true
	}
	return r.ErrMessage != "" && OutOfCreditSign(r.ErrMessage)
}

// QuotaWindow (pure): maps a rate-limited / exhausted turn to the Odea
// `(window, resumeAt, report)` reported via `OnPlanExhausted`.
func (r Result) QuotaWindow(now time.Time) (window string, resumed time.Time, report bool) {
	if !r.RateLimited() {
		return "", time.Time{}, false
	}
	s := strings.ToLower(r.ErrMessage + " " + r.ErrCode)
	switch {
	case strings.Contains(s, "month") || strings.Contains(s, "budget") || strings.Contains(s, "credit") ||
		strings.Contains(s, "billing") || strings.Contains(s, "balance") || strings.Contains(s, "insufficient"):
		return "cycle", NextUTCMidnight(now), true
	case strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily"):
		return "jour", NextUTCMidnight(now), true
	default:
		// Transient Mistral RPS/TPM 429: mark saturated briefly so Odea
		// steers new work elsewhere and recovers automatically.
		return "5h", now.Add(5 * time.Minute), true
	}
}

// OutOfCreditSign (pure): whether an error message signals HTTP 429, rate
// limiting, or exhausted provider credit/quota.
func OutOfCreditSign(s string) bool {
	s = strings.ToLower(s)
	for _, m := range []string{
		"rate-limited", "rate limit", "rate limits exceeded", "ratelimit",
		"quota exceeded", "insufficient_quota", "insufficient quota",
		"too many requests", "http 429", "status 429", "code 429",
		"status: 429", "error 429", "capacity exceeded", "credit balance",
		"monthly limit", "code 1300",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}
