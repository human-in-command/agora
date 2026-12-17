package pi

// The Pi adapter: spawn, delivery (one process per turn), session resume from
// the session file, termination, and the readings (activity, tokens, context,
// model) from what Pi writes. Each turn carries the session's Odea identity
// (ODEA_SESSION_ID, ODEA_SESSION_CODE) so `odea` commands work from the very
// first turn.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/shared/toolcompat"
)

// conversation: a Pi session spawned by the connector (persisted). Key is
// the provisional spawn job AND the Pi `--session-id`, so a later turn —
// or a connector restarted in between — resumes the same session file.
type conversation struct {
	Key        string `json:"key"`
	Job        string `json:"job"`
	Folder     string `json:"folder"`
	Repository string `json:"repository,omitempty"`
	Role       string `json:"role,omitempty"`
	SID        int64  `json:"session_id,omitempty"`
	Code       string `json:"code,omitempty"`
	Terminated bool   `json:"terminated,omitempty"`

	Model     string `json:"model,omitempty"`      // requested at spawn
	Thinking  string `json:"thinking,omitempty"`   // requested at spawn
	TurnModel string `json:"turn_model,omitempty"` // what the session really ran on

	TurnSince string  `json:"turn_since,omitempty"`
	TurnEnd   string  `json:"turn_end,omitempty"`
	Tokens    *tokens `json:"tokens,omitempty"`

	turn          currentTurn
	awaitsFirst   bool
	Persisted     *persistedTurn `json:"persisted_turn,omitempty"`
	ToAcknowledge []string       `json:"to_acknowledge,omitempty"`
	LastTool      string         `json:"last_tool,omitempty"`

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

// Agent: the Pi adapter.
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
	queryModels func(bin string, env []string) ([]verboseModel, error)
	readAuth    func() map[string]bool
	getenv      func(string) string
	turnsFolder string
	sessionsDir string
	followStep  time.Duration
	fileState   string
	home        string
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
	mmu             sync.Mutex
	cache           modelsCache
	deliveries      deliveries.Deliveries
	onPlan          func(provider, window string, resumed time.Time, detail string)

	Journal func(string)
}

// New: creates the Pi adapter.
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
		queryModels: queryAvailableModels,
		getenv:      os.Getenv,
		turnsFolder: filepath.Join(machine.Expand(st), "pi-tours"),
		sessionsDir: filepath.Join(machine.Expand(st), "pi-sessions"),
		followStep:  time.Second,
		fileState:   filepath.Join(machine.Expand(st), "pi.json"),
		home:        machine.PersonalFolder(),
		convs:       map[string]*conversation{},
		byJob:       map[string]*conversation{},
		Journal:     journal,
	}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, a.home)
		if p := machine.FindExecutable("pi"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.readAuth = a.readAuthProviders
	a.load()
	return a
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
	a.mu.Lock()
	judge, checked := a.trust, a.checked
	a.mu.Unlock()
	if judge == nil || !judge(repo) {
		return contract.NewRefusal("project not approved for pi: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", repo)
	}
	if checked == nil || !checked(repo) {
		return contract.NewRefusal("%s — %s (pi)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
}

// AddFields: contract.DeclarationFields — a turn's process lives only for the
// turn, the pid does not designate the conversation.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields { return contract.ToolFields{} }

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.mu.Lock()
	a.declare = f
	a.mu.Unlock()
}

// WireWelcomeSheet: contract.WelcomeSheetByConnector.
func (a *Agent) WireWelcomeSheet(read func(sid int64, short bool) (string, error)) {
	a.mu.Lock()
	a.sheet = read
	a.mu.Unlock()
}

func (a *Agent) binary(conf string) string {
	if conf == "" {
		if v := a.conf.Get("binaire"); pyjson.Truthy(v) {
			conf = pyjson.Str(v)
		}
	}
	if conf != "" {
		return firstFile([]string{machine.Expand(conf)})
	}
	return firstFile(a.candidates())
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
	key := strings.TrimSpace(ref.SessionKey)
	if !KeyRe.MatchString(key) {
		return nil, &contract.No{Reason: "pi session without readable key"}
	}
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	if c == nil {
		return nil, &contract.No{Reason: "pi conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.Terminated {
		return nil, &contract.No{Reason: "pi conversation ended by Odea"}
	}
	s := &contract.LocalSession{Tool: Tool, Key: key, Folder: c.Folder}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s, nil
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
		"agora/session.wake.push": {Via: "one pi --mode json --session-id <job> turn per batch of messages; " +
			"batches arriving during a turn wait for the next one", Reliability: contract.Observed},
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
	if a.deliveries.De(s) != nil {
		return ""
	}
	return "no deliverer: conversation is handed over to the connector at spawn"
}

func (a *Agent) journal(format string, x ...any) {
	if a.Journal != nil {
		a.Journal("pi : " + fmt.Sprintf(format, x...))
	}
}

// -- persisted state -----------------------------------------------------------------------

func (a *Agent) load() {
	b, err := os.ReadFile(a.fileState)
	if err != nil {
		return
	}
	var l []*conversation
	if state.Unmarshal(b, &l) != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range l {
		if c != nil && KeyRe.MatchString(c.Key) {
			a.convs[c.Key] = c
			if c.Job != "" {
				a.byJob[c.Job] = c
			}
		}
	}
}

func (a *Agent) persist() {
	a.mu.Lock()
	l := make([]*conversation, 0, len(a.convs))
	for _, c := range a.convs {
		l = append(l, c)
	}
	b, err := json.MarshalIndent(l, "", "  ")
	a.mu.Unlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(a.fileState), 0o700); err == nil {
		if err := machine.WriteAtomic(a.fileState, b, 0o600); err != nil {
			a.journal("state not written (%v)", err)
		}
	}
}

func (a *Agent) retain(c *conversation) {
	a.mu.Lock()
	a.convs[c.Key] = c
	if c.Job != "" {
		a.byJob[c.Job] = c
	}
	a.mu.Unlock()
	a.persist()
}

// -- spawn ---------------------------------------------------------------------------------

func (a *Agent) samePath(x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	if a.goos == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

func (a *Agent) chosenRepo(folder string) (mainTree, work string, err error) {
	if folder != "" {
		mainTree, work = a.gitRoot(folder), a.workRoot(folder)
	}
	if mainTree == "" || work == "" {
		return "", "", contract.NewRefusal("never run pi outside a git project: %s is not in any project", folder)
	}
	for _, r := range []string{mainTree, work} {
		if a.samePath(r, a.home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run pi on %s: the home directory or a root, "+
				"even if versioned, would include the entire profile", r)
		}
	}
	return mainTree, work, nil
}

func (a *Agent) confEnv() map[string]string {
	out := map[string]string{}
	eo := pyjson.Obj(a.conf.Get("env"))
	for _, k := range eo.Keys() {
		out[k] = pyjson.Str(eo.Get(k))
	}
	return out
}

func (a *Agent) confArgs() []string {
	var out []string
	for _, x := range pyjson.List(a.conf.Get("args")) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (a *Agent) turnEnv(extra map[string]string, role string, sup ...[2]string) []string {
	return machine.LaunchEnv(os.Environ(), discardedEnv, extra, role, sup...)
}

// Launch: contract.Launches.
