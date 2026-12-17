package grok

// The Grok Build adapter: spawn, message delivery, termination, and state
// persistence. Each turn runs with the session's Odea identity
// (`ODEA_SESSION_ID`, `ODEA_SESSION_CODE`) and hardened privacy environment.
//
// The shared agent core (turnspine.Core, embedded below) and the conversation's
// embedded turnspine.Record carry what the turn-based adapters share; this file
// keeps the tool's own names over the shared base.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
	"agora/shared/toolcompat"
)

// conversation: a Grok Build conversation spawned by the connector (persisted).
// Key is the Odea session key (the spawn job); SessionUUID is the UUID fixed
// by the connector for `-s`; Conversation is the attached UUID once a turn
// writes it (resumed via `--resume`). The shared state is the embedded
// turnspine.Record (same JSON tags as every tool, so a state file written by
// an older connector is read and continued); grok adds its own fields.
type conversation struct {
	turnspine.Record
	SessionUUID  string  `json:"session_uuid,omitempty"` // the `-s` UUID fixed at spawn
	Conversation string  `json:"conversation,omitempty"` // the attached Grok session UUID
	Tokens       *tokens `json:"tokens,omitempty"`
}

// Agent: the Grok Build tool adapter — the embedded turnspine.Core is the
// shared agent core; grok adds its own (welcome sheet, version cache, model
// catalog, privacy configuration).
type Agent struct {
	turnspine.Core[*conversation]

	sheet func(sid int64, short bool) (string, error) // the short welcome sheet (prompt.go)

	vmu     sync.Mutex
	version versionCache

	// The model catalog (models.go): its reader (replaceable by tests) and its cache.
	readModels    func(bin string) (string, error)
	mmu           sync.Mutex
	modelsRead    []contract.CatalogModel
	binaryModels  string
	modelsModTime time.Time
	modelsStamp   catalogStamp
	modelsTriedAt time.Time

	// Replaceable by tests.
	genUUID    func() string
	windowOfFn func(model string) int // the context window; nil: windowOf
}

// New creates the Grok Build adapter (`conf`: the `outils.grok` section, nil
// for defaults).
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	a := &Agent{
		Core:       turnspine.NewCore[*conversation](Tool, m, conf, journal),
		readModels: readCLIModels,
		genUUID:    newSessionUUID,
	}
	st := state.StateDir()
	a.Home = machine.PersonalFolder()
	a.TurnsFolder = filepath.Join(machine.Expand(st), "grok-tours")
	a.FileState = filepath.Join(machine.Expand(st), "grok.json")
	a.KeyRe = KeyRe
	a.Discarded = discardedEnv
	// The CLI is a native binary: no shell wrapping.
	a.Wrap = func(argv []string, _ *[]string) []string { return argv }
	a.Candidates = func() []string {
		c := agentCandidates(a.Goos, a.Home)
		if p := machine.FindExecutable("grok"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.wire()
	a.Load()
	return a
}

// wire: the grok hooks of the shared base (the only parts that differ).
func (a *Agent) wire() {
	a.NewConv = a.newConv
	a.CollectFacts = a.collectFacts
	a.Resumable = a.resumable
	a.PrepareTurn = a.prepareTurn
	a.QuotaReport = a.quotaReportHook
}

func (*Agent) Name() string      { return Tool }
func (*Agent) ShortName() string { return Tool }
func (*Agent) Label() string     { return "Grok Build" }

// TestedRange declares the inclusive SemVer range of Grok Build CLI versions
// tested with this adapter.
func (*Agent) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "1.0.0", Max: "1.99.99"}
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

// approved: the repository has the human's trust, otherwise the refusal.
func (a *Agent) approved(repo string) error {
	return turnspine.Approved(&a.Core, repo)
}

// AddFields: contract.DeclarationFields.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields { return contract.ToolFields{} }

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Declare = f
}

// binary: the CLI, resolved each time (`binaire` configuration, otherwise the
// known locations).
func (a *Agent) binary(conf string) string {
	return turnspine.Binary(&a.Core, conf)
}

// DetectInstallation: locates the `grok` binary and reads its version without
// signing in or contacting any remote server.
func (a *Agent) DetectInstallation() (*contract.Installation, error) {
	b := a.binary("")
	if b == "" {
		return nil, nil
	}
	inst := &contract.Installation{Tool: Tool, Binary: b}
	a.vmu.Lock()
	v := a.version.read(b, func() string { return versionOf(b) })
	a.vmu.Unlock()
	if v != "" {
		inst.Version, inst.SourceVersion = v, "grok --version"
	}
	return inst, nil
}

// LocalSession: contract.Tool — the shared base, under the grok name.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return turnspine.LocalSession(&a.Core, ref)
}

// Version: that of the installation.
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
		"agora/host.session.spawn": {Via: "grok --output-format streaming-json --always-approve --no-subagents " +
			"-s <uuid>, declared by the connector before its first turn", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "one grok --resume <uuid> turn per batch of messages",
			Reliability: contract.Observed},
		"agora/session.terminate":  {Via: "current turn process tree killed, no more resumes", Reliability: contract.Assumed},
		"agora/session.model.read": {Via: "the spawn model, passed on each turn (--model)", Reliability: contract.Observed},
		"agora/session.busy.read": {Via: "the grok turn started by the connector is still running (tracked process)",
			Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a turn started by the connector, idle between turns; " +
			"permissions approved by --always-approve", Reliability: contract.Observed},
		"agora/session.tokens.read": {Via: "per-response usage events of each turn, summed over the conversation",
			Reliability: contract.Assumed},
		"agora/session.context.read": {Via: "total tokens of the last usage event: fill level of the last model call",
			Reliability: contract.Assumed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "no on-demand compaction in headless grok mode",
		"agora/host.sessions.list":      "only conversations spawned by the connector are tracked",
	}
}

// LaunchCondition: contract.Launches.
func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "grok not found on this machine"
	}
	if err := a.CheckPrivacyConfig(); err != nil {
		return err.Error()
	}
	return ""
}

// TerminateCondition: contract.Terminates.
func (a *Agent) TerminateCondition(inst *contract.Installation) string {
	return a.LaunchCondition(inst)
}

// DeliverCondition: contract.Delivers.
func (a *Agent) DeliverCondition(s *contract.LocalSession) string {
	if a.Queues.De(s) != nil {
		return ""
	}
	return "no deliverer: conversation is handed over to the connector at spawn"
}

// journal: the service log, under the grok name.
func (a *Agent) journal(format string, x ...any) { a.SpineJournal(format, x...) }

// Used by the model-catalog reads: the machine configuration and the turn env.
func (a *Agent) confEnv() map[string]string { return turnspine.ConfEnv(&a.Core) }
func (a *Agent) confArgs() []string         { return turnspine.ConfArgs(&a.Core) }

// turnEnv builds the environment for a Grok Build turn, always appending
// `hardenedEnv` last so telemetry, trace uploads, auto-updates and subagents
// remain disabled regardless of host or user env settings.
func (a *Agent) turnEnv(extra map[string]string, role string, sup ...[2]string) []string {
	allSup := make([][2]string, 0, len(sup)+len(hardenedEnv))
	allSup = append(allSup, sup...)
	allSup = append(allSup, hardenedEnv...)
	return turnspine.TurnEnv(&a.Core, extra, role, allSup...)
}

// -- spawn --------------------------------------------------------------------

// Launch: contract.Launches — the grok-only prelude (privacy check, model
// default, the prompt, the command validation, the job, the `-s` UUID); the
// declare, launch, follow, fold and termination run in the shared base
// (tools/turnspine).
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("grok not found on this machine")
	}
	mainTree, root, err := turnspine.ChosenRepo(&a.Core, l.Folder)
	if err != nil {
		return nil, err
	}
	if err := a.approved(mainTree); err != nil {
		return nil, err
	}
	if err := a.CheckPrivacyConfig(); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(l.Model)
	if model == "" {
		model = a.defaultModel()
	}
	a.Mu.Lock()
	declare := a.Declare
	a.Number++
	job := fmt.Sprintf("grok-%d-%d", time.Now().Unix(), a.Number)
	a.Mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in headless mode)")
	}
	// The command is checked BEFORE declaring anything — a refused model must
	// not leave a declared session waiting forever — with a throwaway UUID.
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.Goos)
	args := append(a.confArgs(), l.Args...)
	if _, err := GrokCommand(a.Goos, bin, Turn{Invite: instruction, Folder: root, SessionID: newSessionUUID(), Args: args, Model: model}); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := turnspine.DeclareLaunch(&a.Core, job, root, l, model, "")
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, grok not started: %v", err)
	}
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SpineSID()) }, l.Instruction, resend, a.Goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SpineSID())
	}
	// The prompt goes to a private 0600 file: a command line is readable by
	// every local user. Deleted with the turn's outputs.
	promptFile := ""
	if pf, err := a.writePromptFile(turnspine.TurnUnitName(Tool, job), prompt); err == nil {
		promptFile = pf
	}
	turn := Turn{Invite: prompt, PromptFile: promptFile, Folder: root, SessionID: c.SessionUUID, Args: args, Model: model}
	argv, err := GrokCommand(a.Goos, bin, turn)
	if err != nil {
		if promptFile != "" {
			_ = os.Remove(promptFile)
		}
		a.Mu.Lock()
		c.SetSpineTerminated(true)
		c.SetSpineAwaitsFirst(false)
		a.Mu.Unlock()
		a.Persist()
		return nil, contract.NewRefusal("%v", err)
	}
	sup := append(turnspine.Identity(c), [2]string{"ODEA_GROK_JOB", job})
	env := l.Env
	if len(env) == 0 {
		env = a.confEnv()
	}
	// the prompt file goes to LaunchTurn, which records it on the persisted
	// turn before the first turn can end (and deletes it if the start fails)
	if _, err := turnspine.LaunchTurn(&a.Core, c, argv, root, a.turnEnv(env, l.Role, sup...), promptFile); err != nil {
		return nil, err
	}
	a.journal("spawn %s: turn started in %s (session %d, model %s, uuid %s)",
		job, root, c.SpineSID(), model, c.SessionUUID)
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "grok -p", SessionKey: job}, nil
}

// Terminate: contract.Terminates — the shared base, under the grok name.
func (a *Agent) Terminate(launched map[string]any) (string, error) {
	return turnspine.Terminate(&a.Core, launched)
}

// attach: the Grok session of the conversation, persisted.
func (a *Agent) attach(c *conversation, conv, source string) {
	if !SessionRe.MatchString(conv) {
		return
	}
	a.Mu.Lock()
	already := c.Conversation == conv
	previous := c.Conversation
	c.Conversation = conv
	a.Mu.Unlock()
	if already {
		return
	}
	a.Persist()
	if previous != "" {
		a.journal("conversation %s: grok opened another session (%s, was %s), without prior context",
			c.SpineKey(), conv, previous)
		return
	}
	a.journal("spawn %s: Grok session %s attached (%s)", c.SpineJob(), conv, source)
}

// conversationOf: the Grok session UUID to resume ("": not known yet) —
// the attached one, otherwise the one the running first turn already wrote at
// the head of its output, otherwise the UUID fixed at spawn.
func (a *Agent) conversationOf(c *conversation) string {
	a.Mu.Lock()
	conv := c.Conversation
	seed := c.SessionUUID
	var out string
	if c.SpinePersisted() != nil {
		out = c.SpinePersisted().Output
	}
	a.Mu.Unlock()
	if conv != "" {
		return conv
	}
	if out != "" {
		if r := ParseOutput(readHead(out, 64<<10)); r.Session != "" {
			a.attach(c, r.Session, "first turn output header")
			return r.Session
		} else if r.HasEvents && seed != "" {
			a.attach(c, seed, "first turn output header")
			return seed
		}
	}
	return ""
}

// readHead: the start of a file, at most max bytes, cut at the last complete
// line. Missing file: "".
func readHead(path string, max int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, max)
	n, _ := f.Read(b)
	s := string(b[:n])
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return ""
}

// clock: now, replaceable by tests.
func (a *Agent) clock() time.Time { return time.Now() }
