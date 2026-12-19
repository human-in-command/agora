package pi

// The Pi adapter: spawn, delivery (one process per turn), session resume from
// the session file, termination, and the readings (activity, tokens, context,
// model) from what Pi writes. Each turn carries the session's Odea identity
// (ODEA_SESSION_ID, ODEA_SESSION_CODE) so `odea` commands work from the very
// The shared agent core (turnspine.Core, embedded below) and the conversation's
// embedded turnspine.Record carry what the turn-based adapters share; this
// file keeps the tool's own names over the shared base.

import (
	"net"
	"os"
	"path/filepath"
	"sync"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
	"agora/shared/toolcompat"
)

// conversation: a Pi session spawned by the connector (persisted). Key is
// the provisional spawn job AND the Pi `--session-id`, so a later turn —
// or a connector restarted in between — resumes the same session file. The
// shared state is the embedded turnspine.Record (same JSON tags as every
// tool); pi adds its own fields.
type conversation struct {
	turnspine.Record
	Thinking string  `json:"thinking,omitempty"` // requested at spawn
	Tokens   *tokens `json:"tokens,omitempty"`
}

// Agent: the Pi adapter — the embedded turnspine.Core is the shared agent
// core; pi adds its own (session store, model catalog, welcome sheet).
type Agent struct {
	turnspine.Core[*conversation]

	sessionsDir string
	sheet       func(sid int64, short bool) (string, error)
	queryModels func(bin string, env []string) ([]verboseModel, error)
	readAuth    func() map[string]bool
	getenv      func(string) string

	mmu   sync.Mutex
	cache modelsCache

	tmu   sync.Mutex
	turns map[string]*relayTurn // relay turns open on this connector, by output file

	terminate func(pid int) error                   // nil: SIGTERM (tests set their own)
	dial      func(socket string) (net.Conn, error) // nil: the Unix socket (tests set an in-memory pipe)
}

// New: creates the Pi adapter.
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	st := state.StateDir()
	a := &Agent{
		Core:        turnspine.NewCore[*conversation](Tool, m, conf, journal),
		sessionsDir: filepath.Join(machine.Expand(st), "pi-sessions"),
		queryModels: queryAvailableModels,
		getenv:      os.Getenv,
	}
	a.Home = machine.PersonalFolder()
	a.TurnsFolder = filepath.Join(machine.Expand(st), "pi-tours")
	a.FileState = filepath.Join(machine.Expand(st), "pi.json")
	a.KeyRe = KeyRe
	a.Discarded = discardedEnv
	a.Wrap = wrapCommand
	a.Candidates = func() []string {
		c := agentCandidates(a.Goos, a.Home)
		if p := machine.FindExecutable("pi"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.wire()
	a.readAuth = a.readAuthProviders
	a.Load()
	return a
}

// wire: the pi hooks of the shared base (the only parts that differ).
func (a *Agent) wire() {
	a.NewConv = a.newConv
	a.CollectFacts = a.collectFacts
	a.Resumable = a.resumable
	a.PrepareTurn = a.prepareTurn
	a.LaunchFile = a.launchTurnFile
	a.Watch = a.SpineWatch // records a turn's relay socket, plugs a found turn back
}

func (*Agent) Name() string      { return Tool }
func (*Agent) ShortName() string { return Tool }
func (*Agent) Label() string     { return Label }

// TestedRange declares the inclusive SemVer range of Pi versions tested with
// this adapter (1.10.0 was exercised live end to end).
func (*Agent) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "1.10.0", Max: "1.99.99"}
}

// IdentificationVariables: contract.IdentificationHints — Pi injects
// PI_SESSION_ID into the commands its bash/powershell tools run.
func (*Agent) IdentificationVariables() []string { return []string{"PI_SESSION_ID"} }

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

// binary: the pi binary — the configured one, else the first candidate.
func (a *Agent) binary(conf string) string {
	return turnspine.Binary(&a.Core, conf)
}

// DetectInstallation: contract.Tool.
func (a *Agent) DetectInstallation() (*contract.Installation, error) {
	b := a.binary("")
	if b == "" {
		return nil, nil
	}
	inst := &contract.Installation{Tool: Tool, Binary: b}
	if v := versionOf(b); v != "" {
		inst.Version, inst.SourceVersion = v, "pi --version"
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
		"agora/host.session.spawn": {Via: "pi --mode json --no-approve --session-dir <state>/pi-sessions " +
			"--session-id <job> [--model <provider/id>] -- <prompt>, declared by the connector before its first turn", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "one pi --session-id <job> turn per batch of messages (--mode rpc behind a detached relay " +
			"outside Windows: a message arriving during a turn is steered into it and counts as received once the turn's events show it; " +
			"--mode json on Windows: it waits for the next turn)", Reliability: contract.Observed},
		"agora/session.terminate":  {Via: "current turn process tree killed, no more turns (the session file stays)", Reliability: contract.Assumed},
		"agora/session.model.read": {Via: "model_change entry / assistant message of the session file (provider/modelId)", Reliability: contract.Observed},
		"agora/session.busy.read":  {Via: "the pi turn started by the connector is still running (tracked process)", Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a turn (detail: last tool_execution_start toolName), idle between turns; " +
			"Pi asks no tool approval, --no-approve keeps project resources out", Reliability: contract.Observed},
		"agora/session.tokens.read":  {Via: "cumulative usage of the session file (assistant messages + usage entries)", Reliability: contract.Observed},
		"agora/session.context.read": {Via: "last valid assistant usage totalTokens of the session file (Pi's calculateContextTokens)", Reliability: contract.Observed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "no compact trigger held by the connector; Pi compacts at its threshold, and a \"/compact\" message runs a manual compaction",
		"agora/host.sessions.list":      "only conversations spawned by the connector are tracked",
	}
}

func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "pi not found on this machine"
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
func (a *Agent) retain(c *conversation) { a.Retain(c) }

// Used by the model-catalog reads: the machine configuration and the turn env.
func (a *Agent) confEnv() map[string]string { return turnspine.ConfEnv(&a.Core) }

func (a *Agent) turnEnv(extra map[string]string, role string, sup ...[2]string) []string {
	return turnspine.TurnEnv(&a.Core, extra, role, sup...)
}

// Launch: contract.Launches.
