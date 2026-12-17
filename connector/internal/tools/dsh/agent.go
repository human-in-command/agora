package dsh

// The dsh adapter: spawn, delivery (one process per turn), session resume by
// the id of the first `session` event, termination, and the readings
// (activity, tokens, context, model) from what dsh writes. Each turn carries
// the session's Odea identity (ODEA_SESSION_ID, ODEA_SESSION_CODE) so `odea`
// commands work from the very first turn (proven inside the workspace-write
// sandbox: reads and the network pass, only writes are fenced).
//
// The shared agent base (tools/turnspine/base.go) holds what dsh and the
// other turn-based adapters have in common — persisted state, spawn prelude,
// declare/launch, the turn folds, termination, the delivery skeleton; this
// file keeps the dsh names as thin wrappers over it (the tests construct the
// Agent and the conversation directly).

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
	"agora/shared/toolcompat"
)

// conversation: a dsh session spawned by the connector (persisted). Key is
// the provisional spawn job; SessionID is dsh's own session id, read from the
// first turn's first `session` event ("" until then — the first turn runs
// without `--session-id`, a later turn resumes with it).
type conversation struct {
	Key        string `json:"key"`
	Job        string `json:"job"`
	Folder     string `json:"folder"`
	Repository string `json:"repository,omitempty"`
	Role       string `json:"role,omitempty"`
	SID        int64  `json:"session_id,omitempty"`
	Code       string `json:"code,omitempty"`
	Terminated bool   `json:"terminated,omitempty"`

	Model     string `json:"model,omitempty"`          // requested at spawn (provider/model)
	SessionID string `json:"dsh_session_id,omitempty"` // dsh's own id (first session event)
	TurnModel string `json:"turn_model,omitempty"`     // what the session really ran on

	TurnSince string  `json:"turn_since,omitempty"`
	TurnEnd   string  `json:"turn_end,omitempty"`
	Tokens    *tokens `json:"tokens,omitempty"`

	turn          currentTurn
	awaitsFirst   bool
	Persisted     *persistedTurn `json:"persisted_turn,omitempty"`
	ToAcknowledge []string       `json:"to_acknowledge,omitempty"`
	LastTool      string         `json:"last_tool,omitempty"`
	LastPhase     string         `json:"last_phase,omitempty"`

	// firstDone: closed once when the first turn has been folded in.
	firstDone     chan struct{}
	firstSignaled bool
}

// signalFirstDone: closes c.firstDone once (the caller must hold a.mu).
func (a *Agent) signalFirstDone(c *conversation) {
	if c.firstDone == nil || c.firstSignaled {
		return
	}
	c.firstSignaled = true
	close(c.firstDone)
}

// Agent: the dsh adapter.
type Agent struct {
	contract.TurnReporter

	machine contract.Machine
	conf    *pyjson.Object
	goos    string
	// Replaceable by tests.
	candidates  func() []string
	gitRoot     func(string) string
	workRoot    func(string) string
	start       func(argv []string, folder string, env []string) (currentTurn, error)
	launchFile  func(argv []string, folder string, env []string, output, errs string) (currentTurn, error)
	offService  func(cmd []string, unit string) []string
	versionOf   func(binary string, env []string) string
	nodeVersion func(env []string) string
	readRoutes  func() map[string]bool
	turnsFolder string
	homeDir     string // dsh's own state (DSH_HOME), connector-owned
	fileState   string
	patchesDir  string
	home        string
	followStep  time.Duration
	declare     func(sig contract.Signal) (contract.Declared, error)
	sheet       func(sid int64, short bool) (string, error)
	trust       func(folder string) bool
	checked     func(repo string) bool

	jobs sync.WaitGroup

	mu              sync.Mutex
	convs           map[string]*conversation
	byJob           map[string]*conversation
	number          int
	accountProvider string
	deliveries      deliveries.Deliveries
	onPlan          func(provider, window string, resumed time.Time, detail string)

	Journal func(string)
}

// New: creates the dsh adapter.
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	if conf == nil {
		conf = pyjson.New()
	}
	st := state.StateDir()
	a := &Agent{
		machine:     m,
		conf:        conf,
		goos:        m.Name(),
		gitRoot:     machine.GitRoot,
		workRoot:    machine.WorkRoot,
		start:       startTurn,
		launchFile:  startTurnOnFiles,
		offService:  machine.OutsideService,
		versionOf:   versionOf,
		nodeVersion: nodeVersion,
		readRoutes:  nil,
		turnsFolder: filepath.Join(machine.Expand(st), "dsh-tours"),
		homeDir:     filepath.Join(machine.Expand(st), "dsh-home"),
		fileState:   filepath.Join(machine.Expand(st), "dsh.json"),
		patchesDir:  filepath.Join(machine.Expand(st), "dsh-patches"),
		home:        machine.PersonalFolder(),
		followStep:  time.Second,
		convs:       map[string]*conversation{},
		byJob:       map[string]*conversation{},
		Journal:     journal,
	}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, a.home)
		if p := machine.FindExecutable("dsh"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.readRoutes = a.readProfileRoutes
	a.load()
	return a
}

func (*Agent) Name() string      { return Tool }
func (*Agent) ShortName() string { return Tool }
func (*Agent) Label() string     { return Label }

// TestedRange declares the inclusive SemVer range of dsh versions tested with
// this adapter (0.3.0-rc.3 was exercised live end to end).
func (*Agent) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "0.3.0-rc.3", Max: "0.99.99"}
}

// WireTrust: contract.TrustByConnector.
func (a *Agent) WireTrust(judge func(folder string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.trust = judge
}

// WireApproval: contract.RepositoryApproval.
func (a *Agent) WireApproval(checked func(repo string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.checked = checked
}

// ApprovalJudge: contract.ApprovalJudge.
func (a *Agent) ApprovalJudge() func(string) bool {
	return func(path string) bool { return a.approved(path) == nil }
}

func (a *Agent) approved(repo string) error {
	return turnspine.Approved(Tool, a.BaseTrust(), a.BaseChecked(), repo)
}

// AddFields: contract.DeclarationFields — a turn's process lives only for the
// turn, the pid does not designate the conversation.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields { return contract.ToolFields{} }

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.declare = f
}

// WireWelcomeSheet: contract.WelcomeSheetByConnector.
func (a *Agent) WireWelcomeSheet(read func(sid int64, short bool) (string, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sheet = read
}

// binary: the dsh binary — the configured one, else the first candidate.
func (a *Agent) binary(conf string) string {
	return turnspine.Binary(a.conf, conf, a.candidates)
}

// DetectInstallation: contract.Tool. The version probe runs under the
// connector's own environment; on a Node too old for dsh it prints nothing
// and the version stays unknown (the launch guard refuses then).
func (a *Agent) DetectInstallation() (*contract.Installation, error) {
	b := a.binary("")
	if b == "" {
		return nil, nil
	}
	inst := &contract.Installation{Tool: Tool, Binary: b}
	if v := a.versionOf(b, os.Environ()); v != "" {
		inst.Version, inst.SourceVersion = v, "dsh --version"
	}
	return inst, nil
}

// LocalSession: contract.Tool.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return turnspine.LocalSession(a, Tool, ref)
}

func (a *Agent) Version(*contract.LocalSession) string {
	if i, _ := a.DetectInstallation(); i != nil {
		return i.Version
	}
	return ""
}

func (*Agent) Listening() bool   { return true }
func (*Agent) AckOnInput() bool  { return true }
func (*Agent) ReplyFooter() bool { return true }

// AllMeans: contract.AllMeans.
func (*Agent) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/host.session.spawn": {Via: "dsh headless --patch <model.patch> --json --permission-mode workspace-write " +
			"\"<prompt>\" (first turn without --session-id), declared by the connector before its first turn", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "one dsh headless --json turn per batch of messages; " +
			"the session id of the first `session` event resumes the session (--session-id)", Reliability: contract.Observed},
		"agora/session.terminate":  {Via: "current turn process tree killed, no more turns (the dsh session stays on disk)", Reliability: contract.Assumed},
		"agora/session.model.read": {Via: "modelSelection.lastUsed of the projection file (provider/model)", Reliability: contract.Observed},
		"agora/session.busy.read":  {Via: "the dsh turn started by the connector is still running (tracked process)", Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a turn (detail: last status phase / tool), idle between turns; " +
			"headless approvals fail closed, workspace-write fences writes only", Reliability: contract.Observed},
		"agora/session.tokens.read":  {Via: "tokenUsage.totals of the projection file (no request counter: declared missing)", Reliability: contract.Observed},
		"agora/session.context.read": {Via: "contextPressure of the projection file (pressureTokens / contextWindow)", Reliability: contract.Observed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "no compact trigger held by the connector; dsh compacts at its own threshold",
		"agora/host.sessions.list":      "only conversations spawned by the connector are tracked",
	}
}

func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "dsh not found on this machine"
	}
	return ""
}

func (a *Agent) TerminateCondition(inst *contract.Installation) string {
	return a.LaunchCondition(inst)
}

func (a *Agent) DeliverCondition(s *contract.LocalSession) string {
	if a.deliveries.De(s) != nil {
		return ""
	}
	return "no deliverer: conversation is handed over to the connector at spawn"
}

func (a *Agent) journal(format string, x ...any) {
	if a.Journal != nil {
		a.Journal("dsh : " + fmt.Sprintf(format, x...))
	}
}

// -- persisted state (the shared base) ------------------------------------------------------

func (a *Agent) load()                  { turnspine.Load(a) }
func (a *Agent) persist()               { turnspine.Persist(a) }
func (a *Agent) retain(c *conversation) { turnspine.Retain(a, c) }

// -- spawn prelude (the shared base) ---------------------------------------------------------

func (a *Agent) chosenRepo(folder string) (mainTree, work string, err error) {
	return turnspine.ChosenRepo(a.goos, a.home, Tool, folder, a.gitRoot, a.workRoot)
}

func (a *Agent) confEnv() map[string]string { return turnspine.ConfEnv(a.conf) }
func (a *Agent) confArgs() []string         { return turnspine.ConfArgs(a.conf) }

// turnEnv: the turn's environment — the connector's, minus the other
// sessions'/tools' markers, plus dsh's own state (DSH_HOME, telemetry off),
// the machine configuration, the role and the session identity.
func (a *Agent) turnEnv(extra map[string]string, role string, sup ...[2]string) []string {
	ex := make(map[string]string, len(extra)+2)
	for k, v := range extra {
		ex[k] = v
	}
	ex["DSH_HOME"] = a.homeDir
	ex["DSH_TELEMETRY_MODE"] = "DISABLED"
	return turnspine.TurnEnv(discardedEnv, ex, role, sup...)
}

// Launch: contract.Launches.
