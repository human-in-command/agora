package cursor

// The machine's Cursor account, read through the CLI only:
// `cursor-agent status --format json` (who is logged in, their team) and
// `cursor-agent about --format json` (the subscription). Never `cli-config.json`
// (`authInfo`) nor `mcp.json` (guard rail).

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

var (
	// ErrNotLoggedIn: the CLI is not logged in ("Authentication required").
	ErrNotLoggedIn = errors.New("cursor-agent is not signed in")
	// ErrMissing: the CLI cannot be found on this machine.
	ErrMissing = errors.New("cursor-agent not found")
)

// probeTimeout: the timeout of each command (the CLI starts Node).
const probeTimeout = 15 * time.Second

// Account: the identity of the logged in Cursor account. `Email` is read but
// never displayed nor sent: Claude accounts do not display an address.
type Account struct {
	Team, Subscription, Email string
	// TeamID: `status` carries a `teamId` (the account belongs to a team, even if
	// its name is missing). User: the `userId` of `status`.
	TeamID bool
	User   string
}

// Key: `cursor:<team>:<subscription>`, or
// `cursor:perso-<userId>:<subscription>` for a personal account. Each segment is
// reduced to the characters Odea accepts (`[A-Za-z0-9._-]`). "" when the
// identity is not read: a team account without the team name (`teamId` present,
// or a team subscription), or a personal account without `userId`. Observed:
// `status` did not return `teamName` on a machine: the team Cursor account became
// "Personal (Enterprise)" there, one more fake account.
func (c Account) Key() string {
	if strings.TrimSpace(c.Team) != "" {
		return "cursor:" + keySegment(c.Team) + ":" + keySegment(c.Subscription)
	}
	if c.TeamID || teamSubscription(c.Subscription) || strings.TrimSpace(c.User) == "" {
		return ""
	}
	return "cursor:perso-" + keySegment(c.User) + ":" + keySegment(c.Subscription)
}

// teamSubscription: a subscription that only exists for teams.
func teamSubscription(ab string) bool {
	ab = strings.ToLower(ab)
	return strings.Contains(ab, "enterprise") || strings.Contains(ab, "team") || strings.Contains(ab, "business")
}

// Label: "Acme Team (Enterprise)"; displayed after "Cursor — ".
func (c Account) Label() string {
	eq := strings.TrimSpace(c.Team)
	if eq == "" {
		eq = "Personnel"
	}
	return eq + " (" + strings.TrimSpace(c.Subscription) + ")"
}

// keySegment: the text as an identifier segment; "perso" for an empty team,
// "equipe" if nothing readable remains.
func keySegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "perso"
	}
	var b strings.Builder
	dash := false
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_'
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 80 {
		out = strings.Trim(out[:80], "-")
	}
	if out == "" {
		return "equipe"
	}
	return out
}

// ReadAccount: the account, from the JSON outputs of `status` and `about`.
// ErrNotLoggedIn if the CLI says it is not; another error if an output is
// unreadable. Pure.
func ReadAccount(status, about []byte) (*Account, error) {
	if bytes.Contains(status, []byte("Authentication required")) {
		return nil, ErrNotLoggedIn
	}
	v, err := pyjson.Load(status)
	s := pyjson.Obj(v)
	if err != nil || s == nil {
		return nil, errors.New("cursor-agent status: unreadable output")
	}
	if co, _ := s.Get("isAuthenticated").(bool); !co {
		return nil, ErrNotLoggedIn
	}
	u := pyjson.Obj(s.Get("userInfo"))
	c := &Account{}
	c.Team, _ = u.Get("teamName").(string)
	c.Email, _ = u.Get("email").(string)
	c.TeamID = u.Get("teamId") != nil
	if id, ok := pyjson.Int(u.Get("userId")); ok {
		c.User = strconv.FormatInt(id, 10)
	} else if s, ok := u.Get("userId").(string); ok {
		c.User = s
	}
	a, err := pyjson.Load(about)
	ab := pyjson.Obj(a)
	if err != nil || ab == nil {
		return nil, errors.New("cursor-agent about: unreadable output")
	}
	c.Subscription, _ = ab.Get("subscriptionTier").(string)
	if strings.TrimSpace(c.Subscription) == "" {
		return nil, errors.New("cursor-agent about: subscription missing")
	}
	return c, nil
}

// Probe: runs the two commands of the CLI `bin`. Without a window on Windows.
func Probe(bin string) (*Account, error) {
	status, err := output(bin, "status")
	if err != nil {
		if bytes.Contains(status, []byte("Authentication required")) {
			return nil, ErrNotLoggedIn
		}
		return nil, errors.New("cursor-agent status: failed")
	}
	if _, err := ReadAccount(status, []byte("{}")); errors.Is(err, ErrNotLoggedIn) {
		return nil, err
	}
	about, err := output(bin, "about")
	if err != nil {
		return nil, errors.New("cursor-agent about: failed")
	}
	return ReadAccount(status, about)
}

// output: stdout (and, on failure, stderr after it to read the reason).
func output(bin, sub string) ([]byte, error) {
	cmd, end := machine.CommandWithTimeout(probeTimeout, bin, sub, "--format", "json")
	defer end()
	turnspine.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			out = append(out, e.Stderr...)
		}
	}
	return out, err
}

// outputPlain: like output, without `--format json` (`models` does not take it).
func outputPlain(bin, sub string) ([]byte, error) {
	cmd, end := machine.CommandWithTimeout(probeTimeout, bin, sub)
	defer end()
	turnspine.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			out = append(out, e.Stderr...)
		}
	}
	return out, err
}

// AccountBinary: the CLI resolved like that of the `cursor-agent` adapter
// (`binaire` configuration, its known locations, the PATH); "" if absent.
func AccountBinary(conf *pyjson.Object) string {
	a := &Agent{Conf: conf, Goos: machine.LocalePath().Name(), Home: machine.PersonalFolder()}
	if a.Conf == nil {
		a.Conf = pyjson.New()
	}
	a.Candidates = func() []string {
		c := agentCandidates(a.Goos, os.Getenv("LOCALAPPDATA"), a.Home)
		if p := machine.FindExecutable("cursor-agent"); p != "" {
			c = append(c, p)
		}
		return c
	}
	return a.binary("")
}
