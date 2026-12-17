package turnspine

// The single place where a turn is declared done, failed or unfinished. A
// turn-based adapter (pi, dsh) reports only the facts it read (Facts); the
// verdict is computed here, once, for every tool: errProcessExited alone is
// no error (the output decides); a real exit code counts only when the output
// did not decide; an output cut before the last event is not a finished turn
// (messages kept); an error/aborted outcome, or no reply, is failed.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/machine"
)

// Facts: what a tool read in its turn's output — and only that.
type Facts struct {
	Tool       string // the adapter ("pi", "dsh") — prefixes the causes
	Session    string // the session id the output carries
	Settled    bool   // the turn's last event was seen
	Aborted    bool   // the turn was aborted
	Outcome    string // "ok", "error", "aborted", "" (last writer wins)
	ErrMessage string // the error text the output carried
	// CauseFromStderr: the cause was read from the stderr end — the reported
	// error must not append the stderr again.
	CauseFromStderr bool
	ErrStatus       int    // the structured code the output carried, 0 if none
	Stderr          string // the turn's stderr tail
	Requests        int64  // assistant replies seen in the output
	Text            string // the last assistant text
	LastTool        string // the last tool call seen (activity detail)
	Provider        string // the provider the turn ran on
	RateLimited     bool   // the failure is a provider 429 / quota refusal
	// RetryAfter: the delay the tool's own output asked for (Retry-After
	// header) — the queue's backoff honors it over its fixed step. 0: none.
	RetryAfter time.Duration
	// Transient: the tool reported a transient unavailability (cold
	// endpoint): re-pushed soon on the transient progression; every failed
	// batch counts a failure like any other.
	Transient bool
}

// Classify (pure): the verdict on a turn, from the facts the tool read.
// done=true means the turn completed (its messages may be acknowledged);
// done=false means failed or unfinished (its messages are kept), with the
// cause of the failure.
func Classify(f Facts, exitErr error) (done bool, cause string) {
	switch {
	case f.Outcome == "" && exitErr != nil && !errors.Is(exitErr, ErrProcessExited):
		return false, fmt.Sprintf("%s: %s", f.Tool,
			Summary(WithErrors(fmt.Errorf("%s", ExitCode(exitErr)), f.Stderr).Error(), "error"))
	case !f.Settled && f.Outcome != "error" && f.Outcome != "aborted":
		return false, fmt.Sprintf("%s: turn not finished (output cut before the last event)", f.Tool)
	}
	switch {
	case f.Outcome == "error":
		if f.ErrMessage != "" {
			return false, fmt.Sprintf("%s: %s", f.Tool, Summary(f.ErrMessage, "error"))
		}
		return false, fmt.Sprintf("%s: turn ended on an error", f.Tool)
	case f.Outcome == "aborted" || f.Aborted:
		return false, fmt.Sprintf("%s: turn aborted", f.Tool)
	}
	if f.Requests == 0 && f.Text == "" {
		return false, fmt.Sprintf("%s: no assistant reply in the event stream", f.Tool)
	}
	return true, ""
}

// RateLimited (pure): the turn FAILED on a provider 429 / quota refusal (a 429
// recovered by a retry is a success). Only the structured code the output
// carries decides — when there is none, the failure is a plain error, never
// a quota guessed from prose.
func RateLimited(outcome string, status int) bool {
	return outcome == "error" && status == 429
}

// NextUTCMidnight (pure): next UTC midnight.
func NextUTCMidnight(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// QuotaWindow (pure): maps a rate-limited turn to the Odea (window, resumeAt).
func QuotaWindow(rateLimited bool, errMessage string, now time.Time) (window string, resumed time.Time, report bool) {
	if !rateLimited {
		return "", time.Time{}, false
	}
	s := strings.ToLower(errMessage)
	switch {
	case strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily"):
		return "jour", NextUTCMidnight(now), true
	case strings.Contains(s, "month") || strings.Contains(s, "budget") || strings.Contains(s, "credit") ||
		strings.Contains(s, "billing") || strings.Contains(s, "balance") || strings.Contains(s, "insufficient"):
		return "cycle", NextUTCMidnight(now), true
	default:
		// Transient upstream 429 (shared free pool): mark saturated briefly.
		return "5h", now.Add(5 * time.Minute), true
	}
}

// FirstFile: the first existing regular-file candidate, "" if none.
func FirstFile(candidates []string) string {
	for _, c := range candidates {
		if c != "" && machine.IsRegularFile(c) {
			return c
		}
	}
	return ""
}
