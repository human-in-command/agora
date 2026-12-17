package opencode

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/turnwatch"
)

// `opencode run` waits on its own when a free limit is reached or a model is
// gone, for hours and without writing to its output. It says so at once in its
// log, which --print-logs sends to the error output.

// turnSilenceMax: the safety net when the log says nothing.
const turnSilenceMax = 15 * time.Minute

// stoppedByConnector heads the message of the error event of a stopped turn.
const stoppedByConnector = "turn stopped: "

// silentTurnMessage is read as an exhausted subscription, here and by the
// server, so that the subscription is set aside.
const silentTurnMessage = stoppedByConnector + "usage limit reached: nothing written for 15 minutes"

// stoppedTurnRetry: no immediate resume on what has just refused the turn.
const stoppedTurnRetry = time.Hour

// turnSilent (pure): a turn is stuck when it has written nothing at all. One
// that wrote something is never cut: a long tool call stays quiet too.
func turnSilent(written int64, age time.Duration) bool {
	return written == 0 && age >= turnSilenceMax
}

// refusalLine (pure): what a line of the log means for the turn. An exhausted
// plan or a model that no longer exists dooms it; a rate limit may pass by
// itself. A busy upstream is left to OpenCode's own retries, and so are the
// side calls of the small model.
func refusalLine(line string) (string, turnwatch.Verdict) {
	if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, `message="stream error"`) ||
		strings.Contains(line, "small=true") {
		return "", turnwatch.Ignore
	}
	_, quoted, found := strings.Cut(line, "error.error=")
	if !found {
		return "", turnwatch.Ignore
	}
	if v, err := strconv.QuotedPrefix(quoted); err == nil {
		quoted, _ = strconv.Unquote(v)
	}
	s := strings.ToLower(quoted)
	switch {
	case isBusyModel(s):
		return "", turnwatch.Ignore
	case modelGone(s) || OutOfCreditSign(s) && planExhausted(s):
		return summary(quoted, "refused"), turnwatch.Stop
	case OutOfCreditSign(s):
		return summary(quoted, "refused"), turnwatch.Refused
	}
	return "", turnwatch.Ignore
}

// planExhausted: among the refusals for quota or rate, those that last. A bare
// 429 or "rate limit" is a busy model: it says nothing of the plan.
func planExhausted(lower string) bool {
	for _, m := range []string{
		"usage limit", "quota", "credit", "key limit", "spending limit", "month", "per-day", "per day", "daily", "budget", "billing", "balance", "insufficient",
	} {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// isLogLine: a line of the log --print-logs adds to the error output; it is
// not part of the message of a failed turn.
func isLogLine(l string) bool {
	return strings.HasPrefix(l, "level=") || strings.HasPrefix(l, "timestamp=") && strings.Contains(l, " level=")
}

// modelGone: the shared classifier covers the sentences that name the model
// ("model … not found / does not exist", quoted ids, the was/is/has been
// forms). The bare ": not found" suffix is wider — a log line sometimes
// carries only the id — and stays here.
func modelGone(lower string) bool {
	return strings.HasSuffix(lower, ": not found") || contract.ModelGone(lower)
}

// stopEvent (pure): the error event that records why a turn was stopped.
func stopEvent(message string) string {
	status := 429
	if modelGone(strings.ToLower(message)) {
		status, message = 404, "model does not exist: "+message
	}
	if !strings.HasPrefix(message, stoppedByConnector) {
		message = stoppedByConnector + message
	}
	data, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{
		"name": "StoppedByConnector", "data": map[string]any{"message": message, "statusCode": status}}})
	return string(data) + "\n"
}

// watchTurn follows the persisted turn ev until it ends, and stops it when its
// log carries a refusal, or when it stays silent. The stop is recorded as an
// error event in its output, which every way of concluding a turn (piped or
// readopted) already reads. The output is opened in append mode, so a late
// write of the process does not overwrite that event.
func (a *Agent) watchTurn(c *conversation, ev *persistedTurn) {
	a.mu.Lock()
	since := c.TurnSince
	a.mu.Unlock()
	start, err := time.Parse(time.RFC3339Nano, since)
	if ev.PID <= 0 || ev.Output == "" || err != nil {
		return
	}
	log := turnwatch.Watch{Path: ev.Errors, Match: refusalLine}
	for {
		a.mu.Lock()
		current, turn, finished := c.Persisted == ev, c.turn, c.Terminated
		a.mu.Unlock()
		if !current || finished {
			return
		}
		st, statErr := os.Stat(ev.Output)
		var written int64
		if statErr == nil {
			written = st.Size()
		}
		if reason, stop := log.Next(written, time.Now()); stop {
			a.stopTurn(c, ev, turn, reason)
			return
		}
		if statErr == nil && turnSilent(written, time.Since(start)) {
			a.stopTurn(c, ev, turn, silentTurnMessage)
			return
		}
		a.waitTail()
	}
}

func (a *Agent) stopTurn(c *conversation, ev *persistedTurn, turn currentTurn, reason string) {
	if turn == nil && !a.alive(ev.PID, ev.Start) {
		return
	}
	f, err := os.OpenFile(ev.Output, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, err = f.WriteString(stopEvent(reason))
	_ = f.Close()
	if err != nil {
		return
	}
	a.journal("conversation %s: turn stopped (pid %d): %s", c.Job, ev.PID, reason)
	if turn != nil {
		_ = turn.Stop()
		return
	}
	stopPID(ev.PID)
}

// retryAfterFailure: the wait before the batch of a failed resume is retried.
func retryAfterFailure(r Result, attempt int) time.Duration {
	s := strings.ToLower(r.ErrMessage)
	if strings.HasPrefix(s, stoppedByConnector) && (modelGone(s) || planExhausted(s)) {
		return stoppedTurnRetry
	}
	return r.RetryDelay(attempt)
}

func (a *Agent) waitTail() {
	d := a.followStep
	if d <= 0 {
		d = time.Second
	}
	time.Sleep(d)
}
