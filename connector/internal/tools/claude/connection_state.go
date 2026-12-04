// (A): Claude's login state on the machine, reported to Agora on each connector
// heartbeat (contract.Connection). It comes from deconnexion() (the daemon file not
// contradicted by a rewrite of the credentials, or a wake-up blocked on the
// login), completed by `claude auth status --json` (measured: 0.3 s):
//   - `loggedIn: false` reports the logout even without a daemon file
//     (credentials in the system keychain, which nothing else reads);
//   - `loggedIn: true` does NOT contradict it: during a real outage, the
//     credentials were on disk, only their renewal failed — the command probably
//     said "logged in" (not measured during an outage). The return shows in the
//     rewrite of the credentials (connection.go);
//   - `loginExpiresAt`: the expiry, reported to Agora (the card three days ahead
//     will come later: we do not know yet whether it forces a login).
//
// The command does not run on every heartbeat: every authLoggedIn while all is
// well, every authLoggedOut during an outage. Nothing of its output leaves the
// machine apart from these two fields (it carries the account's e-mail address).
package claude

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// authLoggedIn, authLoggedOut: the interval of the `claude auth status` reads.
// Variables: tests shorten them.
var (
	authLoggedIn  = 10 * time.Minute
	authLoggedOut = time.Minute
	authTimeout   = 15 * time.Second
)

// authStatus: what is kept from `claude auth status --json`.
type authStatus struct {
	LoggedIn       *bool  `json:"loggedIn"`
	LoginExpiresAt string `json:"loginExpiresAt"`
}

// ReadAuthStatus: the output of `claude auth status --json` (exit code ignored:
// when not logged in, the CLI may exit with an error and still print its JSON).
// Without `loggedIn`, an error: we do not know.
func ReadAuthStatus(output string) (*authStatus, error) {
	var s authStatus
	if err := json.Unmarshal([]byte(output), &s); err != nil {
		return nil, err
	}
	if s.LoggedIn == nil {
		return nil, errors.New("loggedIn missing")
	}
	return &s, nil
}

func (c *Claude) readAuthStatus() (*authStatus, error) {
	if c.readAuth != nil {
		return c.readAuth()
	}
	bin := c.Binary()
	if bin == "" {
		bin = "claude"
	}
	env := os.Environ()
	if c.root != machine.Expand("~/.claude") {
		env = append(env, "CLAUDE_CONFIG_DIR="+c.root)
	}
	_, out, _, err := c.runCLI([]string{bin, "auth", "status", "--json"}, "", env, authTimeout)
	if err != nil {
		return nil, err
	}
	return ReadAuthStatus(out)
}

// rereadAuth: re-reads `claude auth status` if its interval has passed (lmu not
// held). A failed read changes nothing of what was known.
func (c *Claude) rereadAuth(now time.Time, cut bool) {
	c.lmu.Lock()
	step := authLoggedIn
	if cut || c.authNotLoggedIn {
		step = authLoggedOut
	}
	if !c.authReadAt.IsZero() && now.Sub(c.authReadAt) < step {
		c.lmu.Unlock()
		return
	}
	c.authReadAt = now
	c.lmu.Unlock()
	s, err := c.readAuthStatus()
	if err != nil {
		return
	}
	var expired time.Time
	if t, err := time.Parse(time.RFC3339, s.LoginExpiresAt); err == nil {
		expired = t
	}
	c.lmu.Lock()
	c.authNotLoggedIn, c.authExpiresAt = !*s.LoggedIn, expired
	c.lmu.Unlock()
}

// daemonSince: the start of the logout as reported by the daemon
// (`daemon-auth-status.json`, `since` field, in ms); zero otherwise.
func (c *Claude) daemonSince() time.Time {
	status := filepath.Join(c.root, "daemon-auth-status.json")
	// A file contradicted by a rewrite of the credentials reports a past outage,
	// not this one.
	if LoginToRedo(filepath.Join(c.root, ".credentials.json"), status) == "" {
		return time.Time{}
	}
	b, err := os.ReadFile(status)
	if err != nil {
		return time.Time{}
	}
	var s struct {
		Status string `json:"status"`
		Since  int64  `json:"since"`
	}
	if json.Unmarshal(b, &s) != nil || s.Status != "auth_required" || s.Since <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(s.Since)
}

// pendingOnComputer: the Agora messages held in the queue of the
// conversations the connector knows.
func (c *Claude) pendingOnComputer() int {
	c.lmu.Lock()
	keys := make([]string, 0, len(c.launchedList))
	for _, r := range c.launchedList {
		keys = append(keys, r.Key)
	}
	c.lmu.Unlock()
	views, n := map[string]bool{}, 0
	for _, k := range keys {
		if views[k] {
			continue
		}
		views[k] = true
		n += len(pendingMessages(c.pendingFolder(k)))
	}
	return n
}

// Connection: contract.Connection.
func (c *Claude) Connection() contract.ConnectionState {
	now := time.Now()
	c.rereadAuth(now, c.logout() != "")
	reason := c.logout()
	c.lmu.Lock()
	e := contract.ConnectionState{State: contract.Connected, ExpiresAt: c.authExpiresAt, Pending: -1,
		Source: "fichiers de Claude Code (daemon-auth-status.json, .credentials.json)"}
	since, failed := c.loggedOutSince, c.loginFailedAt
	if c.authNotLoggedIn {
		e.Source = "claude auth status"
	} else if !failed.IsZero() {
		e.Source = "woken job state (~/.claude/jobs/<job>/state.json)"
	}
	c.lmu.Unlock()
	if reason == "" {
		return e
	}
	e.State, e.Reason = contract.Disconnected, reason
	// The real start: the daemon's if it says it, otherwise the first blocked
	// wake-up, otherwise the first observation by this connector.
	switch d := c.daemonSince(); {
	case !d.IsZero() && (since.IsZero() || d.Before(since)):
		e.Since = d
	case !failed.IsZero() && (since.IsZero() || failed.Before(since)):
		e.Since = failed
	default:
		e.Since = since
	}
	e.Pending = c.pendingOnComputer()
	return e
}
