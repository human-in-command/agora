package providers

import (
	"errors"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/cursor"
)

// cursorCacheTTL: `MachineAccounts` is called at each reading of the
// inventory; the CLI (Node) is not run again each time.
const cursorCacheTTL = 5 * time.Minute

// Cursor: the account of the `cursor-agent` CLI, read through its `status`
// and `about` commands, and its personal quota.
type Cursor struct {
	// Journal: the service log, set by the connector (nil: silent).
	Journal func(string)

	probe      func() (*cursor.Account, error)
	cacheTTL   time.Duration
	fetchUsage func(contract.LocalAccount) (*contract.Quotas, error)

	mu      sync.Mutex
	cached  time.Time
	account *cursor.Account
	err     error
	last    string // the last log line, so as not to repeat it

	quotaMu     sync.Mutex
	cachedQuota time.Time
	quota       *contract.Quotas
	quotaErr    error
}

func newCursor(conf *pyjson.Object) *Cursor {
	f := &Cursor{cacheTTL: cursorCacheTTL, probe: func() (*cursor.Account, error) {
		bin := cursor.AccountBinary(conf)
		if bin == "" {
			return nil, cursor.ErrMissing
		}
		return cursor.Probe(bin)
	}}
	f.fetchUsage = f.fetchRealUsage
	return f
}

func (*Cursor) Name() string  { return "cursor" }
func (*Cursor) Label() string { return "Cursor" }

func (*Cursor) WhyNot() map[string]string {
	return nil
}

func (*Cursor) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/account.quota.read": {
		Via:         "GET cursor.com/api/usage-summary (internal dashboard endpoint)",
		Reliability: contract.Observed,
	}}
}

func (f *Cursor) logLine(row string) {
	if row == f.last {
		return
	}
	f.last = row
	if f.Journal != nil && row != "" {
		f.Journal(row)
	}
}

// read: the last probe, run again after `cacheTTL`.
func (f *Cursor) read() (*cursor.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.cached.IsZero() && time.Since(f.cached) < f.cacheTTL {
		return f.account, f.err
	}
	f.account, f.err = f.probe()
	f.cached = time.Now()
	switch {
	case f.err == nil:
		f.logLine("")
	case errors.Is(f.err, cursor.ErrMissing):
		f.logLine("")
	case errors.Is(f.err, cursor.ErrNotLoggedIn):
		f.logLine("cursor accounts: cursor-agent is not signed in (Authentication required), no account")
	default:
		f.logLine("cursor accounts: " + f.err.Error())
	}
	return f.account, f.err
}

// MachineAccounts: the signed-in account; none if the CLI is missing, not
// signed in or unreadable (a log line, without error).
func (f *Cursor) MachineAccounts() ([]contract.LocalAccount, error) {
	c, err := f.read()
	if err != nil || c == nil {
		return nil, nil
	}
	return []contract.LocalAccount{{
		Provider: "cursor", Label: contract.Truncate(c.Label(), 100), Type: "subscription",
		Tools: []string{cursor.AgentTool},
		Conf:  map[string]any{"cle": c.Key(), "identifiants": cursorAuthPath(), "abonnement": c.Subscription},
	}}, nil
}

// Identifier: `cursor:<team or perso-<userId>>:<subscription>`, never the
// address; "" if the identity is not read (no account).
func (*Cursor) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}
