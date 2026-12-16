package opencode

import (
	"os"
	"time"
)

// turnSilenceMax: `opencode run` waits on its own when a free limit is reached,
// for hours and without writing anything.
const turnSilenceMax = 15 * time.Minute

// silentTurnMessage is read as an exhausted subscription, here and by the
// server, so that the subscription is set aside.
const silentTurnMessage = "usage limit reached: nothing written for 15 minutes, turn stopped"

// silentTurnRetry: no immediate resume on the subscription that stayed silent.
const silentTurnRetry = time.Hour

const silentTurnEvent = `{"type":"error","error":{"name":"SilentTurn","data":{"message":"` +
	silentTurnMessage + `","statusCode":429}}}` + "\n"

// turnSilent (pure): a turn is stuck when it has written nothing at all. One
// that wrote something is never cut: a long tool call stays quiet too.
func turnSilent(written int64, age time.Duration) bool {
	return written == 0 && age >= turnSilenceMax
}

// watchSilence follows the persisted turn ev until it ends or writes, and stops
// it when it stays silent. The stop is recorded as an error event in its output,
// which every way of concluding a turn (piped or readopted) already reads.
// The output is opened in append mode, so a late write of the process does not
// overwrite that event.
func (a *Agent) watchSilence(c *conversation, ev *persistedTurn) {
	a.mu.Lock()
	since := c.TurnSince
	a.mu.Unlock()
	start, err := time.Parse(time.RFC3339Nano, since)
	if ev.PID <= 0 || ev.Output == "" || err != nil {
		return
	}
	for {
		a.mu.Lock()
		current, turn, finished := c.Persisted == ev, c.turn, c.Terminated
		a.mu.Unlock()
		if !current || finished {
			return
		}
		st, err := os.Stat(ev.Output)
		if err != nil || st.Size() > 0 {
			return
		}
		if turnSilent(st.Size(), time.Since(start)) {
			a.stopSilentTurn(c, ev, turn)
			return
		}
		a.waitTail()
	}
}

func (a *Agent) stopSilentTurn(c *conversation, ev *persistedTurn, turn currentTurn) {
	if turn == nil && !a.alive(ev.PID, ev.Start) {
		return
	}
	f, err := os.OpenFile(ev.Output, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, err = f.WriteString(silentTurnEvent)
	_ = f.Close()
	if err != nil {
		return
	}
	a.journal("conversation %s: turn silent for %s, stopped (pid %d)", c.Job, turnSilenceMax, ev.PID)
	if turn != nil {
		_ = turn.Stop()
		return
	}
	stopPID(ev.PID)
}

// retryAfterFailure: the wait before the batch of a failed resume is retried.
func retryAfterFailure(r Result, attempt int) time.Duration {
	if r.ErrMessage == silentTurnMessage {
		return silentTurnRetry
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
