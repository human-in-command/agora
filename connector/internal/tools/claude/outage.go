// A failing wake-up is reported. Before, a dead but "wakeable" conversation
// stayed "listening" no matter what: its messages were accepted, put on hold, and
// if the wake-up did not start (not ported on Windows, unknown directory,
// `claude --resume` failing…), they stayed there without anyone knowing. From now
// on, a message that waits while wake-ups have been failing for
// wakeOutageThreshold, with no resume turn recorded (in progress, or finished and
// not yet reported), makes the polling say that the session is dead, with the
// reason: the deliverer detaches it, and Agora makes it leave its threads and
// says so — the human sees it must be restarted. The messages stay on the
// machine: if the conversation comes back (reopened, re-declared), they reach it.
package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// wakeOutageThreshold: the duration of a streak of failed wake-ups beyond which it
// is an outage; noAttemptThreshold: a message waiting without any wake-up having been
// attempted (variables: tests shorten them). A healthy wake-up delivers in less
// than a minute (bg: 60 s at most, and the -p fallback arrives on the second
// failure).
var (
	wakeOutageThreshold = 3 * time.Minute
	noAttemptThreshold  = 10 * time.Minute
)

// noteWake: why the wake-up does not start or does not succeed (lmu not
// held) — a failure of the streak.
func (c *Claude) noteWake(r *launchedConversation, reason string) {
	c.lmu.Lock()
	r.fail(reason)
	c.lmu.Unlock()
}

// fail: a wake-up did not succeed (lmu held) — the reason, and the start of
// the failure streak if it begins.
func (r *launchedConversation) fail(reason string) {
	r.wakeReason = reason
	if r.failingSince.IsZero() {
		r.failingSince = time.Now()
	}
}

// succeed: a wake-up succeeded (lmu held) — the failure streak is closed.
func (r *launchedConversation) succeed() {
	r.wakeReason, r.failingSince, r.seenSince = "", time.Time{}, time.Time{}
	r.wakeFailures = 0
}

// seeWaiting: this connector sees waiting messages (lmu held) — the starting
// point of the no-attempt delay, if it is not already running.
func (r *launchedConversation) seeWaiting(now time.Time) {
	if r.seenSince.IsZero() {
		r.seenSince = now
	}
}

// errorsExcerpt: ": <start of the turn's errors>", or of its output; ""
// without anything readable.
func errorsExcerpt(errorsFile string, output []byte) string {
	b, _ := os.ReadFile(errorsFile)
	t := strings.TrimSpace(string(b))
	if t == "" {
		t = strings.TrimSpace(string(output))
	}
	if t == "" {
		return ""
	}
	return " : " + contract.Prefix(strings.Join(strings.Fields(t), " "), 200)
}

// oldestWait: the drop time of the oldest waiting message (the
// millisecond prefix of the file name), zero without a message.
func oldestWait(d string) time.Time {
	var more time.Time
	for _, f := range pendingMessages(d) {
		n := filepath.Base(f)
		i := strings.Index(n, "-")
		if i <= 0 {
			continue
		}
		ms, err := strconv.ParseInt(n[:i], 10, 64)
		if err != nil {
			continue
		}
		t := time.UnixMilli(ms)
		if more.IsZero() || t.Before(more) {
			more = t
		}
	}
	return more
}

// wakeInOutage: messages have been waiting for this conversation for more than
// wakeOutageThreshold, with no resume turn in progress — the sentence that says so,
// and true. A turn in progress (it can last) is not an outage.
func (c *Claude) wakeInOutage(key string, now time.Time) (string, bool) {
	c.lmu.Lock()
	r := c.byKey(key)
	if r == nil || r.Terminated {
		c.lmu.Unlock()
		return "", false
	}
	e := outageState{turnNoted: r.PID != 0, reason: r.wakeReason, failure: r.failingSince, seen: r.seenSince}
	c.lmu.Unlock()
	e.waiting = oldestWait(c.pendingFolder(key))
	if e.waiting.IsZero() {
		return "", false
	}
	// (C): Claude is logged out on the machine — it is not the conversation that is
	// failing; detaching it would lose its messages.
	e.loggedOut = c.logout() != ""
	reason, outage := outageDecision(e, now)
	if !outage {
		return "", false
	}
	n := len(pendingMessages(c.pendingFolder(key)))
	return fmt.Sprintf("conversation %s stopped and not woken: %d message(s) waiting for %s (%s) — relaunch needed",
		key, n, now.Sub(e.waiting).Round(time.Minute), reason), true
}

// outageState: what the outage decision looks at in a conversation.
type outageState struct {
	turnNoted bool      // a resume turn is recorded (PID): alive, or finished without piloter having reported it yet
	waiting   time.Time // the drop of the oldest waiting message (zero: none)
	loggedOut bool      // Claude logged out on the machine (C)
	reason    string    // the reason of the last failed wake-up
	failure   time.Time // the start of the streak of failed wake-ups (zero: none)
	seen      time.Time // this connector has been seeing waiting messages since (zero: no)
}

// outageDecision: is the conversation failing to wake, and why (pure).
//
// A recorded turn is never an outage, whether it still runs or has just
// finished. Finished, piloter reports it (turnEnd) then restarts the
// conversation with the messages that waited, whatever their age: only the
// failure of that restart counts (the failure streak). Before, the polling passed
// in the second between the process exit and turnEnd, and judged on a "seen
// since" frozen for the whole turn (16 min on a Windows machine: a background
// task held `claude -p` open) — "no wake-up attempted", session detached, message
// never delivered.
//
// Without a turn: the failure streak has lasted for wakeOutageThreshold; without
// any recorded failure, this connector has seen the messages for noAttemptThreshold —
// a watch that attempts nothing is also an outage. Never the age of the messages:
// when the connector restarts, old messages give the wake-ups their chance (an
// earlier version detached a session without attempting anything).
func outageDecision(e outageState, now time.Time) (string, bool) {
	if e.turnNoted || e.waiting.IsZero() || e.loggedOut {
		return "", false
	}
	switch {
	case !e.failure.IsZero():
		if now.Sub(e.failure) < wakeOutageThreshold {
			return "", false
		}
		return e.reason, true
	case e.seen.IsZero() || now.Sub(e.seen) < noAttemptThreshold:
		return "", false
	default:
		return "no wake-up attempted", true
	}
}
