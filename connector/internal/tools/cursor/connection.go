// The login state of cursor-agent on the machine (contract.Connection) and its
// login from the "Pour toi" card (contract.Reconnection). Cursor IDE: out of scope
// (its login is separate).
//
// The proof: `cursor-agent status --format json` says `isAuthenticated: false`,
// or "Authentication required"; authenticated WITH `userInfo` is connected; authenticated
// without it (expired tokens look like that) asks `models`, which fails with "Authentication
// required" when the login is dead; anything else proves nothing. A failure, a timeout, an unreadable output:
// "unknown", never "logged out". The command starts Node (up to 15 s): never in
// the heartbeat, but in the background, every loggedInStatus while all is well,
// and during an outage at a pace that lengthens (cutStatus).
//
// The login: `NO_OPEN_BROWSER=1 cursor-agent login` (cursor-agent 2026.11.11,
// read) — it displays "Authenticating with Cursor…" and the link (`loginUrl`),
// then polls Cursor until the end. Nothing to copy back. The conclusion is re-read
// through `status`. Of the output, only the link leaves the machine (it carries
// the account's e-mail address: "Logged in as …").
package cursor

import (
	"bytes"
	"os"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/loginpilot"
	"agora/connector/internal/pyjson"
)

// The paces of the `status` reads (variables: tests shorten them).
var (
	loggedInStatus = 10 * time.Minute
	cutStatus      = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
)

// StatusState: the state told by the output of
// `cursor-agent status --format json`. Pure.
func StatusState(output []byte) string {
	if bytes.Contains(output, []byte("Authentication required")) {
		return contract.Disconnected
	}
	v, err := pyjson.Load(output)
	s := pyjson.Obj(v)
	if err != nil || s == nil {
		return contract.Unknown
	}
	switch co, ok := s.Get("isAuthenticated").(bool); {
	case !ok:
		return contract.Unknown
	case co:
		return contract.Connected
	}
	return contract.Disconnected
}

// statusNeedsProof: `status` says authenticated but without `userInfo`. cursor-agent answers so
// as soon as tokens exist, expired ones included (it then prints "Logged in (unable to fetch
// user details)"), so this is no proof: `models` is asked. Pure.
func statusNeedsProof(output []byte) bool {
	v, err := pyjson.Load(output)
	s := pyjson.Obj(v)
	if err != nil || s == nil {
		return false
	}
	if co, _ := s.Get("isAuthenticated").(bool); !co {
		return false
	}
	u := pyjson.Obj(s.Get("userInfo"))
	return u == nil || len(u.Keys()) == 0
}

// ModelsState: what `cursor-agent models` adds when `status` could not tell. "Authentication
// required" (standard output or error) is a logout; anything else (a list, a network cut, a
// timeout) proves nothing: unknown, never "logged out". (`about --format json` cannot be
// used: it answers a null e-mail, exit 0, offline as well.) Pure.
func ModelsState(output []byte) string {
	if bytes.Contains(output, []byte("Authentication required")) {
		return contract.Disconnected
	}
	return contract.Unknown
}

// cxState: what the connector knows about the login (cxmu).
type cxState struct {
	currentState string
	since        time.Time
	readAt       time.Time
	inProgress   bool
	cuts         int       // "logged out" reads in a row: the index of the pace
	firstOne     time.Time // the first of these reads
}

// step: the wait before the next read.
func (e *cxState) step() time.Duration {
	if e.cuts == 0 {
		return loggedInStatus
	}
	i := min(e.cuts-1, len(cutStatus)-1)
	return cutStatus[i]
}

// noteDown: a read was made ("unknown" changes nothing of what was known). "Logged
// out" is only said on the second read in a row (one minute after the first): a
// single bad read (the CLI updating itself) makes neither a card nor unreachable
// sessions.
func (e *cxState) noteDown(currentState string, when time.Time) {
	e.readAt = when
	switch currentState {
	case contract.Disconnected:
		e.cuts++
		if e.cuts == 1 {
			e.firstOne = when
		} else if e.currentState != contract.Disconnected {
			e.currentState, e.since = currentState, e.firstOne
		}
	case contract.Connected:
		e.currentState, e.since, e.cuts = currentState, time.Time{}, 0
	}
}

// readStatus: the output of `status` (replaceable by tests).
func (a *Agent) readStatus() ([]byte, error) {
	if a.status != nil {
		return a.status()
	}
	bin := a.binary("")
	if bin == "" {
		return nil, ErrMissing
	}
	return output(bin, "status")
}

// readProof: the output of `models` (replaceable by tests), without `--format json`.
func (a *Agent) readProof() ([]byte, error) {
	if a.proof != nil {
		return a.proof()
	}
	bin := a.binary("")
	if bin == "" {
		return nil, ErrMissing
	}
	return outputPlain(bin, "models")
}

// readState: the state told by `status`, checked with `models` when `status` says
// authenticated without the account (expired tokens look like that).
func (a *Agent) readState() string {
	out, _ := a.readStatus()
	state := StatusState(out)
	if state == contract.Connected && statusNeedsProof(out) {
		proof, _ := a.readProof()
		state = ModelsState(proof)
	}
	return state
}

// reread: one read of the state, in the background.
func (a *Agent) reread() {
	currentState := a.readState()
	a.cxmu.Lock()
	a.cx.noteDown(currentState, time.Now())
	a.cx.inProgress = false
	a.cxmu.Unlock()
}

// Connection: contract.Connection. Returns what is known; starts the read in the
// background if its pace has elapsed.
func (a *Agent) Connection() contract.ConnectionState {
	a.cxmu.Lock()
	defer a.cxmu.Unlock()
	if !a.cx.inProgress && (a.cx.readAt.IsZero() || time.Since(a.cx.readAt) >= a.cx.step()) {
		a.cx.inProgress = true
		go a.reread()
	}
	e := contract.ConnectionState{State: a.cx.currentState, Source: "cursor-agent status", Pending: -1}
	if e.State == "" {
		e.State = contract.Unknown
	}
	if e.State == contract.Disconnected {
		e.Since, e.Reason = a.cx.since, "cursor-agent reports not signed in (\"status\")"
	}
	return e
}

// The login timeouts (variables: tests shorten them).
var (
	loginLinkTimeout = 45 * time.Second
	loginTimeout     = 10 * time.Minute // Agora expires the link after 10 min
)

// loginHosts: the accepted hosts of the link (Agora checks them too, HOTES).
var loginHosts = []string{"cursor.com"}

// Reconnect: contract.Reconnection.
func (a *Agent) Reconnect() (contract.Login, error) {
	bin := a.binary("")
	if bin == "" {
		return nil, ErrMissing
	}
	return loginpilot.Start(&a.guard, loginpilot.Spec{
		Name: "cursor-agent login", Argv: []string{bin, "login"},
		Env: append(os.Environ(), "NO_OPEN_BROWSER=1"), Hosts: loginHosts,
		LinkTimeout: loginLinkTimeout, Timeout: loginTimeout,
		Conclude: func(_ string, _ bool) contract.LoginOutcome { return a.concludeLogin() },
	})
}

// concludeLogin: `status` states the outcome (never the login output).
func (a *Agent) concludeLogin() contract.LoginOutcome {
	currentState := a.readState()
	a.cxmu.Lock()
	a.cx.noteDown(currentState, time.Now())
	a.cxmu.Unlock()
	switch currentState {
	case contract.Connected:
		return contract.LoginOutcome{Connected: true, Message: "Cursor is reconnected"}
	case contract.Disconnected:
		return contract.LoginOutcome{Message: "Cursor login did not complete (page not approved in time, or refused): restart reconnection"}
	}
	return contract.LoginOutcome{Message: "Cursor login finished, but \"cursor-agent status\" is not responding"}
}
