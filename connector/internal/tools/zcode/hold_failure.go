package zcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// errTurn: a failed turn, with the payload of turn.failed (the engine's "retryable"
// lives there) and what the engine's standard error gained during the turn (the
// plan's 429).
type errTurn struct {
	payload map[string]any
	stderr  string
}

func (e *errTurn) Error() string {
	b, _ := json.Marshal(e.payload)
	return fmt.Sprintf("turn failed: %s %s", b, e.stderr)
}

// noResumeWords: a failure carrying one of these words is not resumed —
// authentication and configuration are not repaired by restarting the same engine.
// Judged on the error text (the engine payload, the standard error, the sentinel's
// messages).
var noResumeWords = []string{
	"401", "403", "unauthorized", "forbidden", "invalid api key", "invalid_api_key",
	"authentication unavailable", "key unavailable", "key reader not wired",
	"unknown model", "model not found", "invalid request",
}

// retryableIn: the engine's "retryable", searched in the payload of turn.failed —
// at the first level or nested (under "error" and others; the exact form varies with
// the failure). Returns the value and whether it found it.
func retryableIn(payload map[string]any) (value, found bool) {
	if v, ok := payload["retryable"].(bool); ok {
		return v, true
	}
	for _, v := range payload {
		if sub, ok := v.(map[string]any); ok {
			if r, ok := retryableIn(sub); ok {
				return r, true
			}
		}
	}
	return false, false
}

// resumePossible: does this failure deserve a resume? The engine's `retryable` is
// authoritative when present; without it, the auth and configuration words say no —
// and the doubt favors the resume (bounded anyway: maxResumeAttempts).
func resumePossible(why error) bool {
	if why == nil {
		return false
	}
	var t *errTurn
	if errors.As(why, &t) {
		if r, ok := retryableIn(t.payload); ok {
			return r
		}
	}
	s := strings.ToLower(why.Error())
	for _, m := range noResumeWords {
		if strings.Contains(s, m) {
			return false
		}
	}
	return true
}

// holdFailure: holding failed (engine that does not start, send refused, engine dead
// in the middle of a turn) — it shows in the log, and it is retried on the holding,
// never elsewhere. On a resumable failure, the session is NEITHER closed (it would be
// archived in the ZCode database and the polling would detach the session — the
// promised retry would die with the watch that carries it), NOR the engine cut (the
// resume needs it, dead or alive) — the conversation stays spawned, resume scheduled
// with backoff (15 s, 1 min, 5 min); abandonment, on the other hand, closes and cuts,
// and states its reason in the thread. The messages stay in the box (the caller put
// them back there). An ENDED conversation has no more pause to set nor abandonment to
// say — its failure (the watcher reused by its closing) is logged and nothing more.
func (z *ZCode) holdFailure(r *launchedConversation, orElse string, why error) {
	z.lmu.Lock()
	finished := r.Terminated
	z.lmu.Unlock()
	if finished {
		z.journal("conversation %s: terminal failure (%s: %s) — ended", r.Key, orElse, contract.JournalCause(why.Error()))
		return
	}
	if contract.ModelGone(why.Error()) {
		// model gone: no resume attempt — abandonHold reports TurnGaveUp and
		// closes the session; the session state says to relaunch with another model
		z.abandonHold(r, fmt.Sprintf("model gone (%s)", orElse), why)
		return
	}
	if turnAlreadyRunning(why) {
		z.waitTurnEnd(r, orElse, why)
		return
	}
	z.lmu.Lock()
	r.busySince = time.Time{} // another failure: the wait for a turn is over
	z.lmu.Unlock()
	if !resumePossible(why) {
		z.abandonHold(r, fmt.Sprintf("resume not attempted, non-retryable failure (%s)", orElse), why)
		return
	}
	z.lmu.Lock()
	r.Hold = false
	r.resumeAttempts++
	abandon := r.resumeAttempts > maxResumeAttempts
	var pause time.Duration
	if !abandon {
		pause = resumePause(r.resumeAttempts)
		r.nextTry = time.Now().Add(pause)
	}
	z.persist()
	z.lmu.Unlock()
	if abandon {
		z.abandonHold(r, fmt.Sprintf("resume abandoned after %d attempts (%s)", maxResumeAttempts, orElse), why)
		return
	}
	z.journal("conversation %s: hold failure (%s): %s — messages kept in mailbox, resuming in %s (attempt %d/%d)",
		r.Key, orElse, contract.JournalCause(why.Error()), pause, r.resumeAttempts, maxResumeAttempts)
}

// waitTurnEnd: a "prompt already running" is not a turn failure — the
// conversation stays spawned, engine and session intact, messages in the box (the
// caller put them back there), and the resume comes back after busyPause WITHOUT
// using up resumeAttempts. The wait is bounded: at maxBusyWait since the first
// refusal, abandonment with a reason like the others.
func (z *ZCode) waitTurnEnd(r *launchedConversation, orElse string, why error) {
	z.lmu.Lock()
	if r.busySince.IsZero() {
		r.busySince = time.Now()
	}
	since := time.Since(r.busySince)
	abandon := since > maxBusyWait
	if !abandon {
		r.Hold = false
		r.nextTry = time.Now().Add(busyPause)
	}
	z.persist()
	z.lmu.Unlock()
	if abandon {
		z.abandonHold(r, fmt.Sprintf("resume abandoned: engine still reports a turn in progress after waiting %s (%s)",
			since.Round(time.Second), orElse), why)
		return
	}
	z.journal("conversation %s: a turn is still running in the engine (%s) — waiting without penalty, retrying in %s (waiting %s, max %s)",
		r.Key, orElse, busyPause, since.Round(time.Second), maxBusyWait)
}

// abandonHold: no more automatic resume — the conversation is left to the
// operator: session closed in its engine if it lives, engine cut if it no longer
// serves, reason kept in the table of spawned ones (persisted); the polling returns
// it to the deliverer, which detaches the session WITH it — Odea says so in the
// threads the session leaves. The messages stay in the box. The watcher of a turn in
// flight is REUSED — the engine says nothing about a session closed in mid-flight,
// and the silent wait counted the conversation dead "in flight" forever (the
// observed zombie).
func (z *ZCode) abandonHold(r *launchedConversation, what string, why error) {
	// Summed up here, whole in the failed turn sent to Odea.
	pattern := what + ": " + contract.JournalCause(why.Error())
	key, folder := r.Key, r.Folder
	z.lmu.Lock()
	first := r.Turns == 0
	z.lmu.Unlock()
	// Before the polling sees the end: the session still is in its threads.
	z.TurnGaveUp(key, first, fmt.Sprintf("%s: %v", what, why))
	z.holding.mu.Lock()
	mt := z.holding.byFolder[folder]
	z.holding.mu.Unlock()
	if mt != nil && key != "" {
		mt.resolve(key, "echec {\"error\":\"session closed by Odea\"}")
	}
	if mt != nil && key != "" && mt.m.Alive() {
		_, _ = mt.m.Call(context.Background(), "session/close",
			map[string]any{"sessionId": key})
	}
	z.lmu.Lock()
	r.Hold, r.Terminated = false, true
	r.Abandoned, r.AbandonReason = true, pattern
	r.nextTry, r.resumeAttempts, r.busySince = time.Time{}, 0, time.Time{}
	z.persist()
	z.lmu.Unlock()
	z.closeIfUseless(folder)
	z.journal("conversation %s: %s — messages kept in mailbox, manual resume needed", key, pattern)
}
