package opencode

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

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

// refusalLine (pure): the refusal a line of the log carries, among those the
// turn cannot get past: an exhausted plan, a model that no longer exists. A
// busy upstream is left to OpenCode's own retries, and so are the side calls
// of the small model.
func refusalLine(line string) (string, bool) {
	if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, `message="stream error"`) ||
		strings.Contains(line, "small=true") {
		return "", false
	}
	_, quoted, found := strings.Cut(line, "error.error=")
	if !found {
		return "", false
	}
	if v, err := strconv.QuotedPrefix(quoted); err == nil {
		quoted, _ = strconv.Unquote(v)
	}
	s := strings.ToLower(quoted)
	if isBusyModel(s) {
		return "", false
	}
	if OutOfCreditSign(s) || modelGone(s) {
		return summary(quoted, "refused"), true
	}
	return "", false
}

func modelGone(lower string) bool {
	return strings.HasSuffix(lower, ": not found") ||
		strings.Contains(lower, "model not found") || strings.Contains(lower, "model does not exist")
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
		if reason, stop := log.Next(); stop {
			a.stopTurn(c, ev, turn, reason)
			return
		}
		if st, err := os.Stat(ev.Output); err == nil && turnSilent(st.Size(), time.Since(start)) {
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
	if strings.HasPrefix(r.ErrMessage, stoppedByConnector) {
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
