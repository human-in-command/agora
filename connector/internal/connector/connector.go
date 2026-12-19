// Package connector is the machine's service (formerly `odea-connector`,
// ported as is, function by function). One connector per machine; it carries
// the adapters (machine, tools, providers) and declares on its own the
// machine's capabilities, computed by introspection.
//
// Its loops, each in its goroutine (a slow read blocks none of the others):
//  1. detection and declaration (`PUT /api/v3/connector/installations`);
//  2. choices of the owner (`GET /api/v3/connector/config`);
//  3. actions (long poll `GET /api/v3/connector/actions`): spawn, terminate, browse;
//  4. sessions (`PUT /api/v3/connector/sessions/metrics`);
//  5. accounts (`PUT /api/v3/connector/tool-accounts`);
//  6. restart if the binary changes on disk;
//  7. the local socket of the `odea` command, the hook shims and the watch;
//  8. the delivery of messages and the welcome of the hook shims (package livraison).
//
// Split by responsibility: this file only carries the Connector type, its
// construction and the HTTP calls. See config.go (configuration and choices
// of the owner), metrics.go (sobriety of the session sends), detection.go
// (installed tools and repositories), declaration.go (PUT
// /api/v3/connector/installations), sessions.go (PUT /api/v3/connector/sessions/metrics) and
// accounts.go (PUT /api/v3/connector/tool-accounts).
package connector

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/mcpconf"
	"agora/connector/internal/providers"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/stale"
	"agora/connector/internal/tools"
	"agora/shared/apiv3"
)

// Settings taken from the Python.
const (
	RedeclareS = 3600 * time.Second
	WaitS      = 25
	// The accounts loop probes every 5 min (it had gone to 10 min after
	// Anthropic's usage API answered 429 at a 5-minute pace). Lowering the
	// loop is safe now that the server grants the reading slots — Anthropic
	// stays at 30 min there — and OpenRouter's day counter, which an agent
	// session moves by dozens between readings, needs the 5-minute cadence.
	// Adjustable by `quotas_toutes_les_s`, 120 s at least.
	QuotasS         = 300.0
	MinQuotasS      = 120.0
	MetricsTickS    = 3.0
	MinMetricsTickS = 3.0
	SessionsS       = 15 * time.Second
	RepeatS         = 120.0
	RestartS        = 60 * time.Second
	MetricReminderS = 60.0
	// changing tokens are sent again at most every 15 seconds (the
	// cadence goal: the tokens reach the activity report at least every
	// 15 s during long turns and background tasks). Immediate send on a
	// change of state (idle <-> working) is kept; only the periodic
	// report is 15 s instead of 60 s.
	ActivityTokensS      = 15.0
	SilentActivityS      = 600 * time.Second
	MetricAbsThreshold   = 10_000.0
	MetricShareThreshold = 0.02
	ConfigS              = 300 * time.Second
	DefaultURL           = ""

	CapLaunch    = "agora/host.session.spawn"
	CapTerminate = "agora/session.terminate"
	CapEffort    = "agora/session.effort.set"
	CapBrowse    = "agora/host.fs.browse"
	CapContext   = "agora/session.context.read"
	CapModel     = "agora/session.model.read"
	CapTurn      = "agora/session.busy.read"
	CapActivity  = "agora/session.activity.read"
	CapTokens    = "agora/session.tokens.read"
	CapQuota     = "agora/account.quota.read"

	// GitRepositoryS: the timeout of each git call of RepositoryAllowed — three at
	// worst; the ZCode hook shim waits for its answer (depositTimeout, 3 s on
	// the hook shim side) before declaring the session.
	GitRepositoryS = time.Second

	// Tool decision codes, shared with Odea (apiv3): the reason a capability
	// or a spawn is refused because the owner has not accepted the tool yet
	// (ToConfirm) or has excluded it (IsExcluded). The interface writes the
	// sentence from the code; the tool and the machine travel as data.
	ToConfirm  = string(apiv3.CodeToolToConfirm)
	IsExcluded = string(apiv3.CodeToolExcluded)
)

// Operations: the capabilities held back as long as the user has not confirmed
// the tool.
var Operations = []string{CapLaunch, CapTerminate, CapEffort}

type repos struct {
	detail []machine.Row
	paths  map[string]string
}

// Connector: the state of the service.
type Connector struct {
	Conf    *pyjson.Object
	URL     string
	token   string
	tokenMu sync.RWMutex
	// TokenPath: where the token lives on disk (rotation rewrites it);
	// set by cmd/odea (tokenPath).
	TokenPath string
	// ConfigFile: path of `~/.odea/config.json` (TOFU pinning of the
	// Ed25519 public key when reading `/api/v3/connector/config`).
	ConfigFile string
	// StarterState: the file recording the starter folder (cmd/odea: state/starter.json);
	// empty: no starter folder on this connector.
	StarterState string
	starterOnce  sync.Once
	starter      *starterStore
	Machine      contract.Machine
	Tools        []contract.Tool
	Providers    []contract.Provider
	QuotasS      float64
	Metrics      *float64
	Fingerprint  string
	wakeup       chan struct{}

	// a reconnectable tool says it is disconnected (last heartbeat of the
	// connections): ReconnectionLoop queries Odea.
	reconnectableOutage atomic.Bool

	// disabled account, the calls return the remembered refusal
	// (account_disabled.go).
	account accountOutage

	// Stop: the clean stop of the service (restart after an update).
	Stop func()
	// AfterTerminate: injected by cmd/odea (delivery.Deliverer.DropByKey),
	// optional (nil: no delivery in this service). Called right after a tool
	// has returned `agora/session.terminate`: releases the locally served
	// session, without detaching it — reporting the action (POST
	// /api/v3/connector/actions/{id}/result) already does it on the server side
	// (lancement.rendre), and a separate detachment here races that report
	// ("a quitté le fil" before "terminée" in the thread).
	AfterTerminate func(tool, key, why string)
	// Journal: the service log, injected (New; stderr by default).
	Journal func(string)

	// activities: the activity sent, per session; silentActivity: until when
	// the activity route is silenced. Held by the sessions loop alone.
	activities     map[string]activitySend
	silentActivity time.Time

	// HooksOnConfirm: whether Loop sets the hooks of a tool as soon as the owner
	// confirms it; set by cmd/odea for the installed binary only (a trial binary
	// does not write in the settings of the tools).
	HooksOnConfirm bool
	// hookedTools: the confirmed tools whose hooks were looked at. hooksMu also
	// keeps two repairs from writing the same settings file at once.
	hooksMu     sync.Mutex
	hookedTools map[string]bool

	mu             sync.Mutex
	choices        Choices
	machineName    string
	configVersion  any
	configToReread bool
	rawRules       *contract.Rules
	rules          *contract.Rules
	states         map[string]string
	installations  map[string]*contract.Installation
	repos          map[string]repos
	// perimes: the files of the old Odea, per tool.
	perimes      map[string][]stale.Finding
	discoveredAt time.Time
	probes       map[string]bool // providers already probed (accounts.go)
	// missingIdentities: the providers of which an account is not declared
	// for lack of identity, so as to log it only once.
	missingIdentities map[string]bool
	// prochaines: by account key, the time from which Odea allows reading
	// its quotas again (accounts.go). reportedPlans: by provider, the time
	// of the last direct 429 report (2 min anti-burst).
	reportedPlans map[string]time.Time
	nextOnes      map[string]time.Time
	// turns: see turn_failures.go.
	turns turnTroubles
	// saidUpdate / updateWake: see said_update.go.
	saidUpdate string
	updateWake chan struct{}
	// refused: the 401 series that wakes the update loop (auth_refused.go).
	refused authRefusals
	// immediate wake of SessionsLoop at declaration, delivery or action.
	wakeSessionsCh chan struct{}
	rereadSessions atomic.Bool
}

// WakeSessions: wakes SessionsLoop without waiting for the next
// periodic step; `rereadList` forces an immediate rereading of Odea's list
// of open sessions (newly declared/spawned session).
func (c *Connector) WakeSessions(rereadList bool) {
	if rereadList {
		c.rereadSessions.Store(true)
	}
	if c.wakeSessionsCh == nil {
		return
	}
	select {
	case c.wakeSessionsCh <- struct{}{}:
	default:
	}
}

// TakeRereadSessions: true if an immediate rereading of the session
// list has been requested since the last pass.
func (c *Connector) TakeRereadSessions() bool {
	return c.rereadSessions.Swap(false)
}

// New follows `Connecteur.__init__`. `m`: the machine, injected by the
// caller — never `nil`: the assembly point (cmd/odea) creates it only once
// (`machine.LocalePath()`).
func New(conf *pyjson.Object, token string, m contract.Machine, journal func(string)) *Connector {
	if journal == nil {
		journal = func(m string) {
			_, _ = fmt.Fprintln(os.Stderr, time.Now().Format("2006-01-02T15:04:05")+" odea-connector: "+m)
		}
	}
	url := ""
	if v := conf.Get("url"); pyjson.Truthy(v) {
		url = pyjson.Str(v)
	} else if v := config.Read().URL; v != "" {
		url = v
	} else {
		url = DefaultURL
	}
	c := &Connector{Conf: conf, URL: strings.TrimRight(url, "/"), token: token, Machine: m, Journal: journal,
		choices: ReadChoices(nil), configToReread: true, wakeup: make(chan struct{}, 1),
		updateWake:     make(chan struct{}, 1),
		wakeSessionsCh: make(chan struct{}, 1),
		installations:  map[string]*contract.Installation{}, repos: map[string]repos{}}
	c.rawRules = machine.DiscoveryConf(conf)
	c.rules = EffectiveRules(c.rawRules, c.choices)
	c.Tools = tools.All(m, pyjson.Obj(conf.Get("outils")), journal)
	allowedGlobalMCPs := mcpconf.ReadAllowedGlobals(conf)
	c.states = map[string]string{}
	for _, o := range c.Tools {
		c.states[o.Name()] = ChosenState(c.choices, "outils", o.Name())
		if s, ok := o.(contract.ReportsExhaustedPlan); ok {
			s.OnPlanExhausted(c.ReportOutOfCredit)
		}
		if t, ok := o.(contract.ReportsTurns); ok {
			t.OnTurn(func(r contract.TurnResult) { c.NoteTurn(o.Name(), r) })
		}
		if p, ok := o.(contract.GlobalMCPPolicy); ok {
			p.WireAllowedGlobalMCPs(allowedGlobalMCPs)
		}
	}
	c.Providers = providers.All(pyjson.Obj(conf.Get("comptes")), zcodeCredentials(c.Tools))
	for _, f := range c.Providers {
		if cu, ok := f.(*providers.Cursor); ok {
			cu.Journal = c.Journal
		}
		if oa, ok := f.(*providers.OpenAI); ok {
			oa.SessionQuotas = sessionQuotasFor(c.Tools, oa.Name())
		}
	}
	c.QuotasS = QuotasS
	if v := conf.Get("quotas_toutes_les_s"); pyjson.Truthy(v) {
		if f, ok := pyFloat(v); ok {
			c.QuotasS = math.Max(MinQuotasS, f)
		}
	}
	c.Metrics = MetricsConf(conf)
	c.Fingerprint = Fingerprint()
	return c
}

// zcodeCredentials: ZCode's credentials file (contract.CredentialsPath),
// which the Z.ai provider reads — resolved here rather than imported by
// `internal/providers`: "" if no registered tool carries this capability.
func zcodeCredentials(all []contract.Tool) string {
	for _, o := range all {
		if c, ok := o.(contract.CredentialsPath); ok {
			return c.CredentialsPath()
		}
	}
	return ""
}

// sessionQuotasFor: session-reported plan quotas (contract.SessionQuotas) from
// a tool serving `provider`, resolved here so `internal/providers` does not
// import tool adapters directly.
func sessionQuotasFor(all []contract.Tool, provider string) func() *contract.Quotas {
	for _, o := range all {
		sq, ok := o.(contract.SessionQuotas)
		if !ok {
			continue
		}
		for _, p := range sq.Providers() {
			if p == provider {
				return sq.ReadSessionQuotas
			}
		}
	}
	return nil
}

// toolConf: the tool's section in the configuration (empty object
// otherwise).
func (c *Connector) toolConf(name string) *pyjson.Object {
	if o := pyjson.Obj(pyjson.Obj(c.Conf.Get("outils")).Get(name)); o != nil {
		return o
	}
	return pyjson.New()
}

// LaunchPermission: the permission mode with which the connector spawns
// the sessions of tool `nom` (`outils.<nom>.permission` of its
// configuration, `bypassPermissions` by default) — that of each spawn action
// (actions.go), of the machine's declaration, and of the "Permissions" line
// of the welcome of a session born from an action.
func (c *Connector) LaunchPermission(name string) string {
	return pyjson.Str(pyjson.Or(c.toolConf(name).Get("permission"), "bypassPermissions"))
}

func (c *Connector) tool(name string) contract.Tool {
	for _, o := range c.Tools {
		if o.Name() == name {
			return o
		}
	}
	return nil
}

// RepositoryAllowed: is repository `depot`, where `cwd` runs, a repository of the
// tool on this machine (discovered under the roots confirmed by the user in
// the Machines view, or set in the configuration)? `connu` false: the
// connector has no list (yet) for this tool — the hook shim then falls back
// on its file. A tool excluded by the user: no. A worktree of the declared
// repository counts for it, under a confirmed root — discovery only records
// `.git` folders, a worktree (`.git` file) kept outside the repository
// (`../link-wt/<lot>`) stayed refused although the spawn accepted it
// (allowedWorktree). The lock only covers the map reads: the git calls of
// IsWorktreeOf (bounded, but slow) stay outside.
func (c *Connector) RepositoryAllowed(tool, repo, cwd string) (allowed, known bool) {
	if repo == "" {
		// outside git the shim has no project name to give: the folder's own
		// approval decides (a plain folder the owner ticked).
		return c.ToolState(tool) != "exclu" && c.DeclaredProjectRoot(cwd) != "", true
	}
	c.mu.Lock()
	if c.states[tool] == "exclu" {
		c.mu.Unlock()
		return false, true
	}
	d, ok := c.repos[tool]
	if !ok {
		c.mu.Unlock()
		return false, false
	}
	ch, ok := d.paths[repo]
	if !ok || ch == "" {
		c.mu.Unlock()
		return false, true
	}
	c.mu.Unlock()
	if cwd == "" {
		return true, true
	}
	a, b := filepath.Clean(ch), filepath.Clean(cwd)
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	if a == b || strings.HasPrefix(b, a+string(filepath.Separator)) {
		return true, true
	}
	// a worktree of the declared repository, under a confirmed root.
	return c.UnderConfirmedRoot(b) && machine.IsWorktreeOf(b, a, GitRepositoryS), true
}

// ToolState: the state of a tool according to the user (read at each
// command).
func (c *Connector) ToolState(name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.states[name]
}

// Rules: the rules in use (snapshot).
func (c *Connector) Rules() *contract.Rules {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rules
}

// UnderConfirmedRoot: is `dossier` under a root confirmed by the human (and
// outside exclusions)? The judge of contract.TrustByConnector.
func (c *Connector) UnderConfirmedRoot(folder string) bool {
	r := c.Rules()
	if r == nil {
		return false
	}
	_, ok := machine.AllowedPath(folder, r)
	return ok
}

// Call: a call to Odea with the machine's token.
func (c *Connector) Call(method, path string, body any, timeout time.Duration, session int64) (any, error) {
	return c.CallWithAlias("", method, path, body, timeout, session)
}

// CallWithAlias: like Call, setting X-Agora-Alias when alias is non-empty.
func (c *Connector) CallWithAlias(alias, method, path string, body any, timeout time.Duration, session int64) (any, error) {
	return c.agentCallWithAlias("", alias, method, path, body, timeout, session)
}

// AgentCall: like Call, with a given User-Agent ("": the default).
func (c *Connector) AgentCall(agent, method, path string, body any, timeout time.Duration, session int64) (any, error) {
	return c.agentCallWithAlias(agent, "", method, path, body, timeout, session)
}

func (c *Connector) agentCallWithAlias(agent, alias, method, path string, body any, timeout time.Duration, session int64) (any, error) {
	cl := api.New(c.URL, c.theToken())
	if agent != "" {
		cl.Agent = agent
	}
	cl.Alias = alias
	cl.Ordered = true
	if timeout > 0 {
		cl.Timeout = timeout
	}
	sess := ""
	if session != 0 {
		sess = fmt.Sprint(session)
	}
	return c.keepAccount(func() (any, error) { return cl.Do(method, path, body, sess) })
}

// Download: a binary GET on behalf of the session (an attachment, `agora
// file`), `max` bytes at most.
func (c *Connector) Download(path string, timeout time.Duration, session int64, max int64) (*api.File, error) {
	return c.DownloadWithAlias("", path, timeout, session, max)
}

// DownloadWithAlias: like Download, setting X-Agora-Alias when alias is non-empty.
func (c *Connector) DownloadWithAlias(alias, path string, timeout time.Duration, session int64, max int64) (*api.File, error) {
	cl := api.New(c.URL, c.theToken())
	cl.Alias = alias
	if timeout > 0 {
		cl.Timeout = timeout
	}
	sess := ""
	if session != 0 {
		sess = fmt.Sprint(session)
	}
	var f *api.File
	_, err := c.keepAccount(func() (any, error) {
		var err error
		f, err = cl.Download(path, sess, max)
		return nil, err
	})
	return f, err
}

// Deposit: a binary POST on behalf of the session; the JSON response, ordered like Call.
func (c *Connector) Deposit(path string, bytesList []byte, typ string, timeout time.Duration, session int64) (any, error) {
	return c.DepositWithAlias("", path, bytesList, typ, timeout, session)
}

// DepositWithAlias: like Deposit, setting X-Agora-Alias when alias is non-empty.
func (c *Connector) DepositWithAlias(alias, path string, bytesList []byte, typ string, timeout time.Duration, session int64) (any, error) {
	cl := api.New(c.URL, c.theToken())
	cl.Alias = alias
	cl.Ordered = true
	if timeout > 0 {
		cl.Timeout = timeout
	}
	sess := ""
	if session != 0 {
		sess = fmt.Sprint(session)
	}
	return c.keepAccount(func() (any, error) { return cl.Deposit(path, sess, bytesList, typ) })
}

func (c *Connector) call(method, path string, body any) (any, error) {
	return c.Call(method, path, body, 0, 0)
}
