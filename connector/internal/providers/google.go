package providers

// The Google account of the Antigravity CLI (`agy`), and its quota, read by
// `agy -p /usage` (measured on agy 1.5.14): a local command, with no call to
// the model, which returns lines `<group>\t<window> Limit
// Remaining\t<n>%\t<ISO reset>`:
//
//	Gemini Models	Weekly Limit Remaining	100%	2026-11-28T12:28:18Z
//	Gemini Models	Five Hour Limit Remaining	100%	2026-11-21T17:28:18Z
//	Claude and GPT models	Weekly Limit Remaining	100%	…
//
// Both "Gemini Models" and "Claude and GPT models" groups are returned.
// The rest ("Remaining") becomes a utilization (100 − remainder).
// Local credential/state files (`antigravity-oauth-token` on older agy builds,
// `jetski_state.pbtxt` on newer builds where tokens moved to keyring/state) are
// never read: only their presence alongside `installation_id` indicates that
// the CLI is initialized.

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

const googleCacheTTL = 5 * time.Minute

// ErrNoGoogle: agy not found or not signed in.
var ErrNoGoogle = errors.New("agy missing or not signed in")

var reInstallation = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// Google: the machine's Antigravity account.
type Google struct {
	conf *pyjson.Object
	home string
	// fetchUsage: the output of `agy -p /usage` (replaceable by trials).
	fetchUsage func(bin string) (string, error)

	mu     sync.Mutex
	cached time.Time
	quota  *contract.Quotas
	err    error
}

func newGoogle(conf *pyjson.Object) *Google {
	return &Google{conf: conf, home: machine.PersonalFolder(), fetchUsage: agyUsage}
}

func (*Google) Name() string              { return "google" }
func (*Google) Label() string             { return "Google" }
func (*Google) WhyNot() map[string]string { return nil }

func (*Google) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/account.quota.read": {
		Via: "agy -p /usage (Antigravity CLI, no model call): Gemini and Claude/GPT groups", Reliability: contract.Observed,
	}}
}

func (g *Google) folder() string { return filepath.Join(g.home, ".gemini", "antigravity-cli") }

// binary: the section's `binaire`, otherwise `~/.local/bin/agy`, otherwise
// the PATH or the known locations.
func (g *Google) binary() string {
	if v := g.conf.Get("binaire"); pyjson.Truthy(v) {
		if p := machine.Expand(pyjson.Str(v)); machine.IsRegularFile(p) {
			return p
		}
		return ""
	}
	if p := filepath.Join(g.home, ".local", "bin", "agy"); machine.IsRegularFile(p) {
		return p
	}
	return machine.FindExecutable("agy")
}

// installation: the installation identifier of agy ("": unreadable).
func (g *Google) installation() string {
	b, err := os.ReadFile(filepath.Join(g.folder(), "installation_id"))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if !reInstallation.MatchString(s) {
		return ""
	}
	return s
}

// hasLocalState: true when agy has local state or token files indicating it
// has been initialized/signed in (newer agy builds no longer keep
// antigravity-oauth-token as a plain file).
func (g *Google) hasLocalState() bool {
	for _, name := range []string{"antigravity-oauth-token", "jetski_state.pbtxt"} {
		if machine.IsRegularFile(filepath.Join(g.folder(), name)) {
			return true
		}
	}
	return false
}

// MachineAccounts: one account if agy is installed and initialized.
func (g *Google) MachineAccounts() ([]contract.LocalAccount, error) {
	if g.binary() == "" || !g.hasLocalState() {
		return nil, nil
	}
	inst := g.installation()
	if inst == "" {
		return nil, nil
	}
	return []contract.LocalAccount{{
		Provider: "google", Label: "Google (Antigravity)", Type: "subscription",
		Tools: []string{"gemini"},
		Conf:  map[string]any{"cle": "google:antigravity:" + inst},
	}}, nil
}

// Identifier: `google:antigravity:<installation>` — neither token nor
// address.
func (*Google) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}

func (g *Google) ReadQuotasCondition(contract.LocalAccount) string {
	if g.binary() == "" {
		return "agy (Antigravity CLI) not found"
	}
	return ""
}

func (g *Google) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if g.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadReadFailed
	}
	return ""
}

// ReadQuotas: the last reading, run again after five minutes.
func (g *Google) ReadQuotas(contract.LocalAccount) (*contract.Quotas, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.cached.IsZero() && time.Since(g.cached) < googleCacheTTL {
		return g.quota, g.err
	}
	g.cached = time.Now()
	bin := g.binary()
	if bin == "" {
		g.quota, g.err = nil, ErrNoGoogle
		return g.quota, g.err
	}
	output, err := g.fetchUsage(bin)
	if err != nil {
		g.quota, g.err = nil, &contract.Failure{Reason: "agy -p /usage failed", Code: apiv3.QuotaReadReadFailed}
		return g.quota, g.err
	}
	g.quota, g.err = AgyQuotas(output)
	return g.quota, g.err
}

// agyUsage: `agy -p /usage`, its standard output.
func agyUsage(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(45*time.Second, bin, "-p", "/usage")
	defer end()
	cmd.Dir = os.TempDir()
	out, err := cmd.Output()
	return string(out), err
}

// agyWindows: the name of an agy window, in Agora's.
var agyWindows = map[string]string{"Five Hour Limit Remaining": "5h", "Weekly Limit Remaining": "semaine"}

// agyGroups: normalized agy group names -> canonical quota scope.
var agyGroups = map[string]string{
	"gemini models":         "gemini",
	"claude and gpt models": "claude-gpt",
}

// AgyQuotas (pure): parses both "Gemini Models" and "Claude and GPT models"
// groups from `agy -p /usage`; clears Unix-epoch sentinel reset dates
// (`1970-01-01T00:00:00Z`) returned for untouched 100% windows.
func AgyQuotas(output string) (*contract.Quotas, error) {
	q := &contract.Quotas{Reliability: contract.Observed}
	for _, l := range strings.Split(output, "\n") {
		c := strings.Split(strings.TrimSpace(l), "\t")
		if len(c) != 4 {
			continue
		}
		scope, okGroup := agyGroups[strings.ToLower(strings.TrimSpace(c[0]))]
		if !okGroup {
			continue
		}
		name, ok := agyWindows[strings.TrimSpace(c[1])]
		if !ok {
			continue
		}
		rest, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(c[2]), "%"), 64)
		if err != nil || rest < 0 || rest > 100 {
			continue
		}
		reset := strings.TrimSpace(c[3])
		if t, err := time.Parse(time.RFC3339, reset); err != nil || t.Year() <= 1970 {
			reset = ""
		}
		q.Windows = append(q.Windows, contract.Window{
			Scope: scope, Window: name, Utilization: 100 - rest, ResetAt: reset,
		})
	}
	if len(q.Windows) == 0 {
		return nil, errors.New("agy -p /usage: no readable window")
	}
	return q, nil
}
