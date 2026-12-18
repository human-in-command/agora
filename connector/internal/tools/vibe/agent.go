package vibe

// The Mistral Vibe adapter: spawn, delivery, session resume, context reading,
// rate-limit reporting, and termination. Each turn carries the session's Odea
// identity (`ODEA_SESSION_ID`, `ODEA_SESSION_CODE`) so `odea` commands work
// from the very first turn.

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

// conversation: a Vibe conversation spawned by the connector (persisted).
// Key is the provisional spawn job; Conversation holds the latest Vibe session
// UUID to pass to `--resume`.
type conversation struct {
	Key          string `json:"key"`
	Job          string `json:"job"`
	Conversation string `json:"conversation,omitempty"`
	Folder       string `json:"folder"`
	Repository   string `json:"repository,omitempty"`
	Role         string `json:"role,omitempty"`
	SID          int64  `json:"session_id,omitempty"`
	Code         string `json:"code,omitempty"`
	Terminated   bool   `json:"terminated,omitempty"`

	Model     string `json:"model,omitempty"`
	Thinking  string `json:"thinking,omitempty"`
	TurnModel string `json:"turn_model,omitempty"`

	TurnSince     string  `json:"turn_since,omitempty"`
	TurnEnd       string  `json:"turn_end,omitempty"`
	Tokens        *tokens `json:"tokens,omitempty"`
	turn          currentTurn
	awaitsFirst   bool
	Persisted     *persistedTurn `json:"persisted_turn,omitempty"`
	ToAcknowledge []string       `json:"to_acknowledge,omitempty"`
}

// Agent: the Mistral Vibe adapter.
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
	readCaps    func(bin string) cliCaps
	getenv      func(string) string
	turnsFolder string
	followStep  time.Duration
	fileState   string
	home        string
	declare     func(sig contract.Signal) (contract.Declared, error)
	sheet       func(sid int64, short bool) (string, error)
	trust       func(folder string) bool
	checked     func(repo string) bool

	jobs sync.WaitGroup

	mu         sync.Mutex
	convs      map[string]*conversation
	byJob      map[string]*conversation
	number     int
	vmu        sync.Mutex
	version    versionCache
	deliveries deliveries.Deliveries
	onPlan     func(provider, window string, resumed time.Time, detail string)

	Journal func(string)
}

// New: creates the Mistral Vibe adapter.
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	if conf == nil {
		conf = pyjson.New()
	}
	a := &Agent{
		machine:     m,
		conf:        conf,
		goos:        m.Name(),
		gitRoot:     machine.GitRoot,
		workRoot:    machine.WorkRoot,
		start:       startTurn,
		launchFile:  startTurnOnFiles,
		offService:  machine.OutsideService,
		readCaps:    helpCapsOf,
		getenv:      os.Getenv,
		turnsFolder: filepath.Join(machine.Expand(state.StateDir()), "vibe-tours"),
		followStep:  time.Second,
		fileState:   filepath.Join(machine.Expand(state.StateDir()), "vibe.json"),
		home:        machine.PersonalFolder(),
		convs:       map[string]*conversation{},
		byJob:       map[string]*conversation{},
		Journal:     journal,
	}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, a.home)
		if p := machine.FindExecutable("vibe"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.load()
	return a
}

func (*Agent) Name() string      { return Tool }
func (*Agent) ShortName() string { return Tool }
func (*Agent) Label() string     { return "Mistral Vibe" }

// TestedRange declares the inclusive SemVer range of Mistral Vibe CLI versions
// tested with this adapter.
func (*Agent) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "2.22.0", Max: "3.99.99"}
}

func (a *Agent) vibeHome() string {
	if a.getenv != nil {
		if vh := strings.TrimSpace(a.getenv("VIBE_HOME")); vh != "" {
			return machine.Expand(vh)
		}
	}
	if a.home == "" {
		return ""
	}
	return filepath.Join(a.home, ".vibe")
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
	a.mu.Lock()
	judge, checked := a.trust, a.checked
	a.mu.Unlock()
	if judge == nil || !judge(repo) {
		return contract.NewRefusal("project not approved for vibe: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", repo)
	}
	return machine.CheckProject(machine.Project{Root: repo}, checked)
}

// AddFields: contract.DeclarationFields.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields { return contract.ToolFields{} }

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.mu.Lock()
	a.declare = f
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

func (a *Agent) cliVersionAndCaps(bin string) (string, cliCaps) {
	a.vmu.Lock()
	defer a.vmu.Unlock()
	readCaps := a.readCaps
	return a.version.read(bin, func() string { return versionOf(bin) }, func() cliCaps {
		if readCaps == nil {
			return cliCaps{}
		}
		return readCaps(bin)
	})
}

// DetectInstallation: contract.Tool.
func (a *Agent) DetectInstallation() (*contract.Installation, error) {
	b := a.binary("")
	if b == "" {
		return nil, nil
	}
	inst := &contract.Installation{Tool: Tool, Binary: b}
	v, _ := a.cliVersionAndCaps(b)
	if v != "" {
		inst.Version, inst.SourceVersion = v, "vibe --version"
	}
	return inst, nil
}

// LocalSession: contract.Tool.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !KeyRe.MatchString(key) {
		return nil, &contract.No{Reason: "vibe session without readable key"}
	}
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	if c == nil {
		return nil, &contract.No{Reason: "vibe conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.Terminated {
		return nil, &contract.No{Reason: "vibe conversation ended by Odea"}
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
		"agora/host.session.spawn": {Via: "vibe --prompt --output streaming --auto-approve --trust --workdir <repo> " +
			"[--output-dir <dir>], declared by the connector before its first turn (key: the spawn job)", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "one vibe --prompt --resume <uuid> turn per batch of messages",
			Reliability: contract.Observed},
		"agora/session.terminate":  {Via: "current turn process tree killed, no more resumes", Reliability: contract.Assumed},
		"agora/session.model.read": {Via: "the spawn model (--model / VIBE_ACTIVE_MODEL) and export config", Reliability: contract.Observed},
		"agora/session.busy.read": {Via: "the vibe turn started by the connector is still running (tracked process)",
			Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a turn started by the connector, idle between turns; " +
			"tool approvals granted by --auto-approve", Reliability: contract.Observed},
		"agora/session.tokens.read": {Via: "per-run token usage from export.json / session meta.json, summed over turns",
			Reliability: contract.Observed},
		"agora/session.context.read": {Via: "stats.context_tokens from session meta.json: fill level after the last LLM call",
			Reliability: contract.Observed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "no on-demand compaction in headless vibe",
		"agora/host.sessions.list":      "only conversations spawned by the connector are tracked",
	}
}

func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "vibe not found on this machine"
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

func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

func (a *Agent) journal(format string, x ...any) {
	if a.Journal != nil {
		a.Journal("vibe : " + fmt.Sprintf(format, x...))
	}
}

// -- persisted state ---------------------------------------------------------------------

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
