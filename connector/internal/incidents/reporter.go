// Package incidents provides a lightweight, best-effort, non-blocking reporter
// that posts connector and hook telemetry incidents to POST /api/v3/connector/incidents.
// Reporting errors or network timeouts are silently dropped so callers are never
// blocked or failed by telemetry transport issues.
package incidents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	KindShimError    = "shim_error"
	KindHookFailure  = "hook_failure"
	KindEmptyTurn    = "empty_turn"
	KindWakeFailure  = "wake_failure"
	KindSessionStuck = "session_stuck"
	KindHealthAlert  = "health_alert"
	KindOther        = "other"

	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityError    = "error"
	SeverityCritical = "critical"

	DefaultTimeout = 2 * time.Second
	maxInFlight    = 8
	maxMsgRunes    = 500
)

// Incident describes a single connector or hook incident to report to Agora.
type Incident struct {
	Kind        string         `json:"kind"`
	Severity    string         `json:"severity,omitempty"`
	SessionCode string         `json:"session_code,omitempty"`
	Agent       string         `json:"agent,omitempty"`
	Machine     string         `json:"machine,omitempty"`
	Tool        string         `json:"tool,omitempty"`
	Message     string         `json:"message"`
	Details     map[string]any `json:"details,omitempty"`
	OccurredAt  string         `json:"occurred_at,omitempty"`
}

// Reporter sends best-effort incident reports to the Agora server.
type Reporter struct {
	URL     string
	Token   string
	TokenFn func() string
	Machine string
	Timeout time.Duration
	HTTP    *http.Client

	sem chan struct{}
}

// New creates a Reporter configured with a short timeout and bounded concurrency.
func New(baseURL string, tokenFn func() string, machine string) *Reporter {
	return &Reporter{
		URL:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		TokenFn: tokenFn,
		Machine: strings.TrimSpace(machine),
		Timeout: DefaultTimeout,
		HTTP:    &http.Client{},
		sem:     make(chan struct{}, maxInFlight),
	}
}

func (r *Reporter) token() string {
	if r == nil {
		return ""
	}
	if r.TokenFn != nil {
		if t := strings.TrimSpace(r.TokenFn()); t != "" {
			return t
		}
	}
	return strings.TrimSpace(r.Token)
}

func (r *Reporter) timeout() time.Duration {
	if r == nil || r.Timeout <= 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

func (r *Reporter) httpClient() *http.Client {
	if r != nil && r.HTTP != nil {
		return r.HTTP
	}
	return http.DefaultClient
}

func (r *Reporter) acquire() bool {
	if r == nil {
		return false
	}
	if r.sem == nil {
		return true
	}
	select {
	case r.sem <- struct{}{}:
		return true
	default:
		return false
	}
}

func (r *Reporter) release() {
	if r != nil && r.sem != nil {
		<-r.sem
	}
}

// Report dispatches an incident asynchronously without blocking or failing the caller.
func (r *Reporter) Report(inc Incident) {
	if r == nil || strings.TrimSpace(r.URL) == "" || r.token() == "" {
		return
	}
	if !r.acquire() {
		return
	}
	go func() {
		defer func() {
			_ = recover()
			r.release()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), r.timeout())
		defer cancel()
		_ = r.ReportSync(ctx, inc)
	}()
}

// ReportSync posts a single incident synchronously within ctx/Timeout.
func (r *Reporter) ReportSync(ctx context.Context, inc Incident) error {
	if r == nil {
		return errors.New("incident reporter is nil")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(r.URL), "/")
	tok := r.token()
	if baseURL == "" || tok == "" {
		return errors.New("incident reporter missing URL or token")
	}
	if inc.Kind == "" {
		inc.Kind = KindOther
	}
	if inc.Severity == "" {
		inc.Severity = SeverityWarning
	}
	if inc.Machine == "" {
		inc.Machine = r.Machine
	}
	inc.Message = truncateRunes(strings.TrimSpace(inc.Message), maxMsgRunes)
	if inc.Message == "" {
		inc.Message = inc.Kind
	}
	if inc.OccurredAt == "" {
		inc.OccurredAt = time.Now().UTC().Format(time.RFC3339Nano)
	}

	payload, err := json.Marshal(inc)
	if err != nil {
		return err
	}

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), r.timeout())
		defer cancel()
	} else if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.timeout())
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v3/connector/incidents", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agora-Token", tok)
	req.Header.Set("User-Agent", "agora-connecteur/1")

	resp, err := r.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New(resp.Status)
	}
	return nil
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}

var (
	defaultMu sync.RWMutex
	defaultR  *Reporter
)

// SetDefault installs the process-wide best-effort incident reporter.
func SetDefault(r *Reporter) {
	defaultMu.Lock()
	defaultR = r
	defaultMu.Unlock()
}

// Default returns the currently installed process-wide incident reporter, or nil.
func Default() *Reporter {
	defaultMu.RLock()
	r := defaultR
	defaultMu.RUnlock()
	return r
}

// Report sends inc via the process-wide default reporter, if configured.
// It never blocks and never returns an error.
func Report(inc Incident) {
	if r := Default(); r != nil {
		r.Report(inc)
	}
}
