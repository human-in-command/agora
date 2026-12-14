// (C): no longer lose a message while Claude is logged out on the machine. A
// real night: the daemon no longer renewed its token (00:21 → 03:56); the
// connector woke 4 conversations (`claude --bg --resume`, code 0, text seen in
// the transcript: "success"), each task stopped at once on "Login reached its
// time limit", and their messages, taken off the queue at wake-up, were never
// delivered again (they stayed unanswered).
//
// From now on:
//   - the machine is said to be logged out when the daemon says so
//     (connection.go: daemon-auth-status.json not contradicted by a rewrite of the
//     credentials), or when a wake-up has just hit the login;
//   - while logged out, the watch does not wake: messages stay in the queue, the
//     outage (outage.go) is not counted — the session is not detached —, and the
//     return of the login delivers them;
//   - each `--bg` wake-up re-reads the job state (`~/.claude/jobs/<job>/
//     state.json`): blocked on the login, its messages go back to the queue and
//     the machine is noted as logged out;
//   - guard rail against a false observation (a stale daemon file): a single
//     trial wake-up per logoutProbe, all conversations together; if it
//     fails, it loses nothing.
package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// logoutProbe: the interval of trial wake-ups during a logout;
// wakeLoginTimeout: how long the job state is re-read after a `--bg` wake-up
// (measured: "blocked" 3 s after the job is created); wakeLoginStep: its pace.
// Variables: tests shorten them.
var (
	logoutProbe      = 10 * time.Minute
	wakeLoginTimeout = 15 * time.Second
	wakeLoginStep    = 500 * time.Millisecond
)

// LoggedOutReason: the start of what the log and the polling say about a
// conversation held back by the logout.
const LoggedOutReason = "Claude signed out on this machine"

// LogoutSign: does this text (job state, turn output) say that the CLI
// must log in again? The two measured forms: `detail` "Login reached its time
// limit", `needs` "login required — run /login · …".
func LogoutSign(s string) bool {
	return strings.Contains(s, "Login reached its time limit") || strings.Contains(s, "/login")
}

// logout: "" if nothing indicates that Claude is logged out on the
// machine, otherwise the reason. Lmu not held.
func (c *Claude) logout() string {
	ident := filepath.Join(c.root, ".credentials.json")
	reason := ""
	// The daemon file only counts if the credentials are on disk: without them
	// (system keychain), nothing would contradict it after a login (it is never
	// reset, measured).
	if _, err := os.Stat(ident); err == nil &&
		LoginToRedo(ident, filepath.Join(c.root, "daemon-auth-status.json")) != "" {
		reason = LoggedOutReason + " (daemon requests claude login)"
	}
	var modTime time.Time
	if st, err := os.Stat(ident); err == nil {
		modTime = st.ModTime()
	}
	c.lmu.Lock()
	defer c.lmu.Unlock()
	if reason == "" && c.authNotLoggedIn {
		// (A): `claude auth status` says "not logged in" (connection_state.go) —
		// credentials in the keychain, for instance.
		reason = LoggedOutReason + " (claude auth status: not signed in)"
	}
	if !c.loginFailedAt.IsZero() {
		if modTime.After(c.loginFailedAt) {
			// Credentials rewritten since the blocked wake-up: logged in again.
			c.loginFailedAt = time.Time{}
		} else if reason == "" {
			reason = LoggedOutReason + " (wake-up blocked on \"Login reached its time limit\" at " +
				c.loginFailedAt.Format("15:04") + ")"
		}
	}
	switch {
	case reason == "" && !c.loggedOutSince.IsZero():
		c.loggedOutSince = time.Time{}
		c.journal("Claude connection restored on this machine: wake-ups resuming")
	case reason != "" && c.loggedOutSince.IsZero():
		c.loggedOutSince = time.Now()
		c.probedAt = c.loggedOutSince
		c.journal("%s: messages stay on this machine until connection returns", reason)
	}
	return reason
}

// probeAnyway: logged out, does this wake-up still go, as a trial? Only one
// per logoutProbe for the whole machine. Lmu not held.
func (c *Claude) probeAnyway(now time.Time) bool {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	if now.Sub(c.probedAt) < logoutProbe {
		return false
	}
	c.probedAt = now
	return true
}

// noteFailedLogin: a wake-up hit the login — the machine is logged out until the
// next rewrite of the credentials. Lmu not held.
func (c *Claude) noteFailedLogin() {
	c.lmu.Lock()
	c.loginFailedAt = time.Now()
	c.lmu.Unlock()
}

// holdForLogout: the watch does not wake (lmu not held). Neither
// failure nor waiting-without-attempt runs: the polling does not report the
// outage during the logout, nor right after its return.
func (c *Claude) holdForLogout(r *launchedConversation, reason string, now time.Time) {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	r.wakeReason, r.failingSince, r.seenSince = reason, time.Time{}, now
}

// jobBlockedOnLogin: after a `--bg` wake-up started at `depuis`, does the job
// state say, within wakeLoginTimeout, that the task stopped on the login? Returns
// the state text, "" otherwise. A state from before the wake-up (file not
// rewritten since) does not count; a turn that moves forward (a detail that is
// not the login, or "done") closes the wait.
func (c *Claude) jobBlockedOnLogin(job string, since time.Time) string {
	return c.jobBlockedOnLoginUntil(job, since, nil)
}

func readJobLoginState(path string, since time.Time) (detail string, done bool) {
	st, err := os.Stat(path)
	if err != nil || st.ModTime().Before(since) {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var e struct {
		State  string `json:"state"`
		Detail string `json:"detail"`
		Needs  string `json:"needs"`
	}
	if json.Unmarshal(b, &e) != nil {
		return "", false
	}
	if e.State == "blocked" && (LogoutSign(e.Detail) || LogoutSign(e.Needs)) {
		if e.Detail != "" {
			return e.Detail, true
		}
		return e.Needs, true
	}
	if e.State == "done" || e.State == "blocked" || (e.State == "working" && e.Detail != "") {
		return "", true
	}
	return "", false
}

func (c *Claude) jobBlockedOnLoginUntil(job string, since time.Time, stop <-chan struct{}) string {
	path := filepath.Join(c.root, "jobs", job, "state.json")
	timeout, step := wakeLoginTimeout, wakeLoginStep
	end := time.Now().Add(timeout)
	// The file clock is coarse (Linux: a few ms behind time.Now): a one second
	// margin; the state of a previous wake-up is minutes old.
	since = since.Add(-time.Second)
	for {
		if detail, done := readJobLoginState(path, since); done {
			return detail
		}
		if !time.Now().Before(end) {
			return ""
		}
		timer := time.NewTimer(step)
		select {
		case <-stop:
			timer.Stop()
			return ""
		case <-timer.C:
		}
	}
}

// wakeBlockedOnLogin: the `--bg` wake-up started but the task stopped on the
// login — its messages go back to the queue, the machine is noted as logged out.
// It is not a wake-up failure: neither a -p fallback (it would hit the same
// wall), nor a failure streak (the outage would detach the session).
func (c *Claude) wakeBlockedOnLogin(r *launchedConversation, detail string) {
	e, a := c.inProgressFolder(r.Key), c.pendingFolder(r.Key)
	_ = os.MkdirAll(a, 0o700)
	for _, f := range files(e) {
		if identFromName(filepath.Base(f)) != "" {
			_ = move(f, filepath.Join(a, filepath.Base(f)))
		}
	}
	c.noteFailedLogin()
	cause := contract.JournalCause(detail)
	c.holdForLogout(r, LoggedOutReason+" ("+cause+")", time.Now())
	c.TurnFailed(r.Key, false, LoggedOutReason+" ("+detail+")")
	c.lmu.Lock()
	r.nextTry = time.Now().Add(failurePauseMin)
	c.lmu.Unlock()
	c.journal("conversation %s: wake-up blocked on login (%s); messages requeued until connection returns",
		r.Key, cause)
}

// startFirstLoginWatch tracks the post-spawn login check goroutine so callers
// (and tests) can cancel and join it cleanly without leaking goroutines.
func (c *Claude) startFirstLoginWatch(key, job string, since time.Time) {
	c.watchMu.Lock()
	if c.watchStop == nil {
		c.watchStop = make(chan struct{})
	}
	stop := c.watchStop
	select {
	case <-stop:
		c.watchMu.Unlock()
		return
	default:
	}
	c.watchWg.Add(1)
	c.watchMu.Unlock()
	go func() {
		defer c.watchWg.Done()
		c.watchFirstLogin(key, job, since, stop)
	}()
}

// stopWatches cancels and waits for all background login-watch goroutines.
func (c *Claude) stopWatches() {
	c.watchMu.Lock()
	if c.watchStop == nil {
		c.watchStop = make(chan struct{})
	}
	stop := c.watchStop
	select {
	case <-stop:
	default:
		close(stop)
	}
	c.watchMu.Unlock()
	c.watchWg.Wait()
}

// watchFirstLogin: the first turn of a spawn stops on the login — the machine
// is noted as logged out, and Agora hears that the spawn failed.
func (c *Claude) watchFirstLogin(key, job string, since time.Time, stop <-chan struct{}) {
	detail := c.jobBlockedOnLoginUntil(job, since, stop)
	if detail == "" {
		return
	}
	c.noteFailedLogin()
	c.TurnFailed(key, true, LoggedOutReason+" ("+detail+")")
}
