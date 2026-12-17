package connector

// What Odea hears of the turns that fail: the cause of a spawn whose first
// turn fails, and, once per series, that a session can no longer be woken.

import (
	"fmt"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const (
	// wakeFailures: a wake-up may fail once or twice and then pass; a missing
	// sign-in is said at once.
	wakeFailures = 3
	// turnReportRetry: between two attempts of a report Odea did not take.
	turnReportRetry = time.Minute
)

// turnTroubles: the failures in a row of each session. Its lock is taken under
// no other.
type turnTroubles struct {
	mu        sync.Mutex
	bySession map[string]*turnTrouble
}

type turnTrouble struct {
	failures  int
	reported  bool
	triedAt   time.Time
	succeeded bool // a success of this session was already seen since start
}

// due: records how a turn ended; true when Odea must hear of the failure now.
// A success resets the failure series; whether the success is reported is
// decided by successDue and marked by markSuccess — only once the server has
// answered, so a lost success is sent again.
func (t *turnTroubles) due(id string, r contract.TurnResult, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r.Cause == "" {
		if x := t.bySession[id]; x != nil {
			x.failures, x.reported, x.triedAt = 0, false, time.Time{}
		}
		return false
	}
	x := t.bySession[id]
	if x == nil {
		if t.bySession == nil {
			t.bySession = map[string]*turnTrouble{}
		}
		x = &turnTrouble{}
		t.bySession[id] = x
	}
	x.failures++
	if x.reported || now.Sub(x.triedAt) < turnReportRetry {
		return false
	}
	if !r.First && !r.GaveUp && x.failures < wakeFailures && !contract.SignInNeeded(r.Cause) && !contract.ModelGone(r.Cause) {
		return false
	}
	x.reported, x.triedAt = true, now
	return true
}

// successDue: a success is reported the FIRST time a session succeeds since
// the connector started (so a restart never leaves a failure uncleared),
// then only a success that follows a reported failure. It only peeks:
// markSuccess is called once the server has answered, so a lost report is
// sent again on the next success.
func (t *turnTroubles) successDue(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.bySession[id]
	if x == nil {
		return true
	}
	return !x.succeeded || x.reported
}

// markSuccess: the server answered the success report.
func (t *turnTroubles) markSuccess(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.bySession[id]
	if x == nil {
		if t.bySession == nil {
			t.bySession = map[string]*turnTrouble{}
		}
		x = &turnTrouble{}
		t.bySession[id] = x
	}
	x.succeeded = true
	x.reported = false
}

// unsent: the report did not reach Odea, the next failure tries again.
func (t *turnTroubles) unsent(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if x := t.bySession[id]; x != nil {
		x.reported = false
	}
}

// wait: the spawn did work before its first turn failed; that failure counts
// as one of the wake-ups in a row.
func (t *turnTroubles) wait(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if x := t.bySession[id]; x != nil {
		x.reported, x.triedAt = false, time.Time{}
	}
}

// NoteTurn: contract.ReportsTurns, for the tool `tool`.
func (c *Connector) NoteTurn(tool string, r contract.TurnResult) {
	id := tool + "|" + r.Key
	if r.Cause == "" {
		// a turn that really succeeded: the only report that clears a
		// 'turn' failure state on the session
		report := c.turns.successDue(id)
		c.turns.due(id, r, time.Now()) // resets the failure series
		if !report {
			return
		}
		go func() {
			if _, err := c.Call("POST", "/api/v3/connector/turn-success",
				pyjson.O("session_key", r.Key), 5*time.Second, 0); err != nil {
				// not marked: the next success reports again
				c.Journal(fmt.Sprintf("%s: successful turn not reported to Odea (%v)", tool, err))
				return
			}
			c.turns.markSuccess(id)
		}()
		return
	}
	if !c.turns.due(id, r, time.Now()) {
		return
	}
	send := func() {
		body := pyjson.O("session_key", r.Key, "cause", contract.PublicCause(r.Cause),
			"kind", string(contract.ClassifyFailure(r.Cause)),
			"sign_in", contract.SignInNeeded(r.Cause), "first_turn", r.First, "gave_up", r.GaveUp)
		answer, err := c.Call("POST", "/api/v3/connector/turn-failures", body, 5*time.Second, 0)
		if err != nil {
			c.turns.unsent(id)
			c.Journal(fmt.Sprintf("%s: failed turn not reported to Odea (%v)", tool, err))
			return
		}
		if pyjson.Truthy(pyjson.Obj(answer).Get("wait")) {
			c.turns.wait(id)
		}
	}
	if r.First || r.GaveUp {
		send()
		return
	}
	go send()
}
