package update

// Redeploying the connector without cutting the turns in flight.
//
// The finding: the `agora.service` unit is in KillMode=control-group — any
// restart of the service (`agora mettre-a-jour` by hand, which does
// `systemctl --user restart`) kills the `zcode app-server` engines being
// held; the in-place restart of the hourly update (exec, same PID) cuts
// their pipes. Resumption is automatic (conversation resumed, message
// returned to the mailbox), but the turn in flight is lost.
//
// The choice: the update WAITS until no turn is in flight before restarting
// the service, at most MaxTurnsWait; beyond that it restarts anyway, and
// logs it. Simpler and safer than taking the engines out of the control
// group (they would then survive a deliberate stop, orphans nobody knows any
// more).
//
// The wait comes AFTER downloading and trying the new binary, and BEFORE
// replacing it (Install, parameter `attendre`): the trial noted in
// etat/maj.json (Since) starts at the replacement, and the rollback guard
// (ReadyTimeout, counted from Since) must not see the wait for turns as a
// failed start. Between the end of the wait and the restart only the
// replacement remains (two renames): a turn starting within that window of a
// few milliseconds would be lost, and resumed as today.

import (
	"fmt"
	"strings"
	"time"
)

// Bounds of the wait for turns in flight: 60 seconds — the time when a
// redeployment had to wait for the end of turns (10 min, measured: 2 min 30
// on one release) is ending: having the engines survive the restart is the
// next piece of work, and until then a turn cut at 60 s is lost and resumed
// as today (the conversation resumes on its own, its message returned to the
// mailbox). The deadline of the drain's suspension
// (delivery.suspensionDeadline, 90 s) covers it by far: a healthy install —
// trial, wait, replacement — fits under it, the guard only fires for a
// command that disappeared.
const (
	MaxTurnsWait  = 60 * time.Second
	TurnsWaitStep = 10 * time.Second
)

// AwaitTurns: waits until `inFlight` returns no turn any more, consulting it
// every `pas`, at most `max`. Returns true if the delay is exceeded (the
// restart will cut turns, logged). No turn in flight at the call: returns
// false right away, without sleeping or logging. `dormir` nil: time.Sleep.
// `journal` nil: silent. The elapsed time is the sum of the pauses (the
// query itself is instantaneous: a lock, a /proc).
func AwaitTurns(inFlight func() []string, max, step time.Duration, sleep func(time.Duration), journal func(string)) bool {
	if sleep == nil {
		sleep = time.Sleep
	}
	if journal == nil {
		journal = func(string) {}
	}
	turns := inFlight()
	if len(turns) == 0 {
		return false
	}
	journal(fmt.Sprintf("update: %d turn(s) in flight (%s): restart deferred until completion (at most %s)",
		len(turns), strings.Join(turns, ", "), max))
	var elapsed time.Duration
	for elapsed < max {
		d := min(step, max-elapsed)
		sleep(d)
		elapsed += d
		if turns = inFlight(); len(turns) == 0 {
			journal(fmt.Sprintf("update: no turns in flight after %s: restarting", elapsed))
			return false
		}
	}
	journal(fmt.Sprintf("update: %s timeout reached, %d turn(s) still in flight (%s): restarting anyway "+
		"(these turns are lost; conversations resume on their own with messages returned to the mailbox)",
		max, len(turns), strings.Join(turns, ", ")))
	return true
}

// WithoutTurnOf: the turns in flight except that of session `cle` — the first
// defect of the drain: `agora mettre-a-jour` run from the turn of an agent
// session is itself among the turns in flight and would wait for itself; the
// service removes the calling session's turn from the returned list. The
// designations end with the key: "conversation tenue <key>" (ZCode), "tour
// cursor-agent <key|job>" (Cursor) — so the key cannot be caught in the
// middle of a designation. Empty `cle`: the list as is (an install run from
// a terminal without a session waits for everyone, as before). Returns the
// filtered list, and yes if the key's turn was in it.
func WithoutTurnOf(turns []string, key string) ([]string, bool) {
	if key == "" {
		return turns, false
	}
	var out []string
	yes := false
	for _, t := range turns {
		if strings.HasSuffix(t, " "+key) {
			yes = true
			continue
		}
		out = append(out, t)
	}
	return out, yes
}

// ForceTurns: `agora mettre-a-jour --forcer` — the restart does not wait.
// Says clearly which turns in flight are cut (none: says nothing); returns
// true if there were any.
func ForceTurns(inFlight func() []string, journal func(string)) bool {
	if journal == nil {
		journal = func(string) {}
	}
	turns := inFlight()
	if len(turns) == 0 {
		return false
	}
	journal(fmt.Sprintf("update --force: restarting immediately, %d turn(s) in flight interrupted (%s) "+
		"(these turns are lost; conversations resume on their own with messages returned to the mailbox)",
		len(turns), strings.Join(turns, ", ")))
	return true
}
