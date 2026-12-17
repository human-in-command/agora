package dsh

// The dsh adapter: spawn, delivery (one process per turn), session resume by
// the id of the first `session` event, termination, and the readings
// (activity, tokens, context, model) from what dsh writes. Each turn carries
// the session's Odea identity (ODEA_SESSION_ID, ODEA_SESSION_CODE) so `odea`
// The shared agent core (turnspine.Core, embedded below) and the conversation's
// embedded turnspine.Record carry what the turn-based adapters share; this
// file keeps the tool's own names over the shared base.

import (
	"os"
	"path/filepath"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
	"agora/shared/toolcompat"
)

// conversation: a dsh session spawned by the connector (persisted). Key is
// the provisional spawn job; SessionID is dsh's own session id, read from the
// first turn's first `session` event ("" until then — the first turn runs
// without `--session-id`, a later turn resumes with it). The shared state is
// the embedded turnspine.Record (same JSON tags as every tool); dsh adds its
// own fields.
type conversation struct {
	turnspine.Record
	SessionID string  `json:"dsh_session_id,omitempty"` // dsh's own id (first session event)
	LastPhase string  `json:"last_phase,omitempty"`
	Tokens    *tokens `json:"tokens,omitempty"`
}

// Agent: the dsh adapter — the embedded turnspine.Core is the shared agent
// core; dsh adds its own (home, patches, version probes, routes, welcome sheet).
type Agent struct {
	turnspine.Core[*conversation]

	homeDir     string // dsh's own state (DSH_HOME), connector-owned
	patchesDir  string
	sheet       func(sid int64, short bool) (string, error)
	versionOf   func(binary string, env []string) string
	nodeVersion func(env []string) string
	readRoutes  func() map[string]bool
}

// New: creates the dsh adapter.
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	st := state.StateDir()
	a := &Agent{
		Core:        turnspine.NewCore[*conversation](Tool, m, conf, journal),
		homeDir:     filepath.Join(machine.Expand(st), "dsh-home"),
		patchesDir:  filepath.Join(machine.Expand(st), "dsh-patches"),
		versionOf:   versionOf,
		nodeVersion: nodeVersion,
	}
	a.Home = machine.PersonalFolder()
	a.TurnsFolder = filepath.Join(machine.Expand(st), "dsh-tours")
	a.FileState = filepath.Join(machine.Expand(st), "dsh.json")
	a.KeyRe = KeyRe
	a.Discarded = discardedEnv
	a.Wrap = wrapCommand
	a.Candidates = func() []string {
		c := agentCandidates(a.Goos, a.Home)
		if p := machine.FindExecutable("dsh"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.wire()
	a.readRoutes = a.readProfileRoutes
	a.Load()
	return a
}

// wire: the dsh hooks of the shared base (the only parts that differ).
func (a *Agent) wire() {
	a.NewConv = a.newConv
	a.CollectFacts = a.collectFacts
	a.Resumable = a.resumable
	a.PrepareTurn = a.prepareTurn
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
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Trust = judge
}

// WireApproval: contract.RepositoryApproval.
func (a *Agent) WireApproval(checked func(repo string) bool) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Checked = checked
}

// ApprovalJudge: contract.ApprovalJudge.
func (a *Agent) ApprovalJudge() func(string) bool {
	return func(path string) bool { return a.approved(path) == nil }
}

func (a *Agent) approved(repo string) error {
	return turnspine.Approved(&a.Core, repo)
}

// AddFields: contract.DeclarationFields — a turn's process lives only for the
// turn, the pid does not designate the conversation.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields { return contract.ToolFields{} }

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Declare = f
}

// WireWelcomeSheet: contract.WelcomeSheetByConnector.
func (a *Agent) WireWelcomeSheet(read func(sid int64, short bool) (string, error)) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.sheet = read
}

// binary: the dsh binary — the configured one, else the first candidate.
func (a *Agent) binary(conf string) string {
	return turnspine.Binary(&a.Core, conf)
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
	return turnspine.LocalSession(&a.Core, ref)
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
	if a.Queues.De(s) != nil {
		return ""
	}
	return "no deliverer: conversation is handed over to the connector at spawn"
}

// -- persisted state (the shared base) ------------------------------------------------------

func (a *Agent) load()                  { a.Load() }
func (a *Agent) persist()               { a.Persist() }
func (a *Agent) retain(c *conversation) { a.Retain(c) }

// -- spawn prelude (the shared base) ---------------------------------------------------------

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
	return turnspine.TurnEnv(&a.Core, ex, role, sup...)
}

// Launch: contract.Launches.
