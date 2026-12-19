// The adapter: spawn, delivery and end of a conversation (see the package
// documentation). Each turn starts with the session's Odea identity
// (ODEA_SESSION_ID, ODEA_SESSION_CODE): `odea` works from the first turn.
package opencode

// The shared agent core (turnspine.Core, embedded below) and the conversation's
// embedded turnspine.Record carry what the turn-based adapters share; this
// file keeps the tool's own names over the shared base.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"odea/connector/internal/contract"
	"odea/connector/internal/machine"
	"odea/connector/internal/pyjson"
	"odea/connector/internal/state"
	"odea/connector/internal/tools/turnspine"
	"odea/shared/apiv3"
	"odea/shared/toolcompat"
)

// conversation: a conversation spawned by the connector (persisted). Key is
// the spawn job; Conversation is OpenCode's own session (`ses_…`), read from a
// turn's output. The shared state is the embedded turnspine.Record (same JSON
// tags as every tool, so a state file written by an older connector is read and
// continued); opencode adds its own fields.
type conversation struct {
	turnspine.Record
	Conversation string   `json:"conversation,omitempty"` // OpenCode's session (`ses_…`)
	Variant      string   `json:"variant,omitempty"`      // the reasoning level of the spawn
	Tokens       *tokens  `json:"tokens,omitempty"`
	Counted      *counted `json:"counted,omitempty"` // the steps of the current turn already in Tokens
	// coldStartMargin: extra startup grace when launching against a cold
	// endpoint (warm == false); zero when already warm or not applicable.
	coldStartMargin time.Duration       // runtime, not serialized
	settling        string              // runtime: the key of the turn being folded in (see stepcount.go)
	settlingSteered map[string][]string // runtime: the hands that turn had sent and not seen
	settlingErrs    string              // runtime: that turn's error file (its server files sit beside it)
}

// Agent: the OpenCode adapter — the embedded turnspine.Core is the shared agent
// core; opencode adds its own (welcome sheet, version cache, model catalog).
type Agent struct {
	turnspine.Core[*conversation]

	sheet func(sid int64, short bool) (string, error) // the short welcome sheet (prompt.go)

	vmu     sync.Mutex
	version versionCache

	// The model catalog (models.go): its reader (replaceable by tests) and its cache.
	readModels       func(bin, provider string) (string, error)
	mmu              sync.Mutex
	modelsRead       []contract.CatalogModel
	modelsByProvider map[string]*providerCatalogCache
	binaryModels     string
	modelsModTime    time.Time
	modelsTriedAt    time.Time
	modelsProvider   string

	// Test hooks for deterministic cold-start / transient retry timing.
	sleep func(time.Duration)
	now   func() time.Time

	// Turns behind a server (serverturn.go, steering.go).
	serve   bool // wrap the turns in the helper (set by New; tests build bare agents)
	smu     sync.Mutex
	books   map[string]*turnspine.HandBook // the hands of the turns in flight, by turn key
	polling map[string]bool
	// attaching: conversations watched until the session of their running turn attaches.
	attaching map[string]bool
	ended     map[string]bool      // turn keys whose book is gone
	reads     map[string]*stepRead // the step-driven readings of the turn of each conversation
}

// New: the OpenCode adapter. `conf`: its section of the machine configuration
// (nil: defaults).
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	a := &Agent{
		Core:       turnspine.NewCore[*conversation](Tool, m, conf, journal),
		readModels: readCLIModels,
	}
	st := state.StateDir()
	a.Home = machine.PersonalFolder()
	a.TurnsFolder = filepath.Join(machine.Expand(st), "opencode-tours")
	a.FileState = filepath.Join(machine.Expand(st), "opencode.json")
	a.KeyRe = KeyRe
	a.Discarded = discardedEnv
	a.Wrap = func(argv []string, _ *[]string) []string { return argv } // native binary, no shell
	a.Candidates = func() []string {
		c := agentCandidates(a.Goos, a.Home)
		if p := machine.FindExecutable("opencode"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.Sleep = a.wait
	a.serve = true
	a.LaunchFile = a.launchTurnFile
	a.wire()
	a.Load()
	return a
}

// wire: the opencode hooks of the shared base (the only parts that differ).
func (a *Agent) wire() {
	a.NewConv = a.newConv
	a.CollectFacts = a.collectFacts
	a.Resumable = a.resumable
	a.PrepareTurn = a.prepareTurn
	a.Watch = a.watchTurnHook
	a.Settling = a.noteSettling
	a.FirstRetry = a.firstRetry
	a.QuotaReport = a.quotaReportHook
}

func (*Agent) Name() string      { return Tool }
func (*Agent) ShortName() string { return Tool }
func (*Agent) Label() string     { return "OpenCode" }

// SupportsParallelAccounts: contract.ParallelAccounts — OpenCode accepts
// `--model <provider>/<model>` per turn and runs independent sessions across
// multiple accounts in parallel without cross-account interference.
func (*Agent) SupportsParallelAccounts() bool { return true }

// TestedRange declares the inclusive SemVer range of OpenCode CLI versions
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

// ApprovalJudge: contract.ApprovalJudge — without a judge, no repository is
// considered approved.
func (a *Agent) ApprovalJudge() func(string) bool {
	return func(path string) bool { return a.approved(path) == nil }
}

// approved: the repository has the human's trust, otherwise the refusal.
func (a *Agent) approved(repo string) error {
	return turnspine.Approved(&a.Core, repo)
}

// AddFields: contract.DeclarationFields — nothing more (no pid: the turn has
// not started yet when the session declares itself).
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

// modernCLI: whether the CLI at bin is 2.x or later, from `--version` (cached).
func (a *Agent) modernCLI(bin string) bool {
	a.vmu.Lock()
	v := a.version.read(bin, func() string { return versionOf(bin) })
	a.vmu.Unlock()
	return ModernCLI(v)
}

// DetectInstallation: the CLI and its version (`--version`); absent: nil,
// without error.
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
		inst.Version, inst.SourceVersion = v, "opencode --version"
	}
	return inst, nil
}

// LocalSession: contract.Tool — the shared base, under the opencode name.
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

// Listening, AckOnInput, ReplyFooter: the connector resumes it itself (it is
// listening); a message has only entered on the success of the turn that carries
// it; each message carries the reply instruction.
func (*Agent) Listening() bool   { return true }
func (*Agent) AckOnInput() bool  { return true }
func (*Agent) ReplyFooter() bool { return true }

// AllMeans: contract.AllMeans.
func (*Agent) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"odea/host.session.spawn": {Via: "opencode run --format json --dir <repo> --auto, declared by the connector " +
			"before its first turn (key: the spawn job)", Reliability: contract.Observed},
		"odea/session.wake.push": {Via: "one opencode run --session <ses_…> turn per batch of messages",
			Reliability: contract.Observed},
		"odea/session.terminate":  {Via: "current turn process tree killed, no more resumes", Reliability: contract.Assumed},
		"odea/session.model.read": {Via: "the spawn model, passed on each turn (--model)", Reliability: contract.Observed},
		"odea/session.busy.read": {Via: "the opencode turn started by the connector is still running (tracked process)",
			Reliability: contract.Observed},
		"odea/session.activity.read": {Via: "working during a turn started by the connector, idle between turns; " +
			"permissions approved by --auto", Reliability: contract.Observed},
		"odea/session.tokens.read": {Via: "step_finish tokens of each turn, summed over the conversation",
			Reliability: contract.Observed},
		"odea/session.context.read": {Via: "total tokens of the last step_finish: the fill level of the last model call",
			Reliability: contract.Observed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"odea/session.compact.trigger": "no on-demand compaction in opencode run",
		"odea/host.sessions.list":      "only conversations spawned by the connector are tracked",
	}
}

// LaunchCondition: contract.Launches.
func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "opencode not found on this machine"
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

// journal: the service log, under the opencode name.
func (a *Agent) journal(format string, x ...any) { a.SpineJournal(format, x...) }

// -- persisted state (the shared base) ------------------------------------------------------

func (a *Agent) persist() { a.Persist() }

// Used by the model-catalog reads: the machine configuration and the turn env.
func (a *Agent) confEnv() map[string]string { return turnspine.ConfEnv(&a.Core) }
func (a *Agent) confArgs() []string         { return turnspine.ConfArgs(&a.Core) }

func (a *Agent) turnEnv(extra map[string]string, role string, sup ...[2]string) []string {
	return turnspine.TurnEnv(&a.Core, extra, role, sup...)
}

// clock / wait: the test hooks behind the base's Sleep.
func (a *Agent) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *Agent) wait(d time.Duration) {
	if d <= 0 {
		return
	}
	if a.sleep != nil {
		a.sleep(d)
		return
	}
	time.Sleep(d)
}

// -- spawn -------------------------------------------------------------------------------

// Launch: contract.Launches — the opencode-only prelude (model normalization
// and default, the prompt, the command validation, the job); the declare,
// launch, follow, fold and termination run in the shared base (tools/turnspine).
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("opencode not found on this machine")
	}
	mainTree, root, err := turnspine.ChosenRepo(&a.Core, l.Folder)
	if err != nil {
		return nil, err
	}
	if err := a.approved(mainTree); err != nil {
		return nil, err
	}
	provider := strings.ToLower(strings.TrimSpace(l.Provider))
	model := strings.TrimSpace(l.Model)
	if model != "" && !strings.Contains(model, "/") && provider != "" {
		model = provider + "/" + model
	}
	if model == "" {
		if model = a.defaultModelFor(provider); model == "" {
			provLabel := provider
			if provLabel == "" {
				provLabel = a.catalogProvider()
			}
			return nil, contract.NewCodedRefusal(apiv3.CodeNoUsableModel, "no model known for opencode (opencode models %s --verbose "+
				"returned none): spawn refused rather than falling back to an unintended model", provLabel)
		}
	}
	if provider == "" {
		if p, _, ok := strings.Cut(model, "/"); ok {
			provider = p
		}
	}
	a.Mu.Lock()
	declare := a.Declare
	a.Number++
	job := fmt.Sprintf("opencode-%d-%d", time.Now().Unix(), a.Number)
	a.Mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in opencode run)")
	}
	// The command is checked before declaring anything (the instruction already
	// within the limit).
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.Goos)
	args := append(a.confArgs(), l.Args...)
	turn := Turn{Invite: instruction, Folder: root, Args: args, Model: model, Variant: strings.TrimSpace(l.Reasoning), Modern: a.modernCLI(bin)}
	if _, err := OpenCodeCommand(a.Goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := turnspine.DeclareLaunch(&a.Core, job, root, l, model, turn.Variant)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, opencode not started: %v", err)
	}
	// Right after the declaration, before anything else: the brief reaches the session's
	// queue as soon as the session is declared; the prompt will carry it, so it must be
	// delivered before anything can hand it to a turn a second time.
	a.acknowledgeBrief(job, l.BriefMsg)
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SpineSID()) }, l.Instruction, resend, a.Goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SpineSID())
	}
	turn.Invite = prompt
	argv, _ := OpenCodeCommand(a.Goos, bin, turn)
	argv = a.withServer(argv, turn.Modern)
	sup := append(turnspine.Identity(c), [2]string{"ODEA_OPENCODE_JOB", job})
	env := l.Env
	if len(env) == 0 {
		env = a.confEnv()
	}
	launchEnv := a.turnEnv(env, l.Role, sup...)
	if _, err := turnspine.LaunchTurn(&a.Core, c, argv, root, launchEnv, ""); err != nil {
		return nil, err
	}
	if c.coldStartMargin > 0 {
		a.journal("spawn %s: turn started in %s (session %d, model %s, cold-start margin %s)",
			job, root, c.SpineSID(), model, c.coldStartMargin)
	} else {
		a.journal("spawn %s: turn started in %s (session %d, model %s)", job, root, c.SpineSID(), model)
	}
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "opencode run", SessionKey: job}, nil
}

// Terminate: contract.Terminates — the shared base, under the opencode name.
func (a *Agent) Terminate(launched map[string]any) (string, error) {
	return turnspine.Terminate(&a.Core, launched)
}

// attach: OpenCode's session of the conversation, persisted.
func (a *Agent) attach(c *conversation, conv, source string) {
	a.Mu.Lock()
	already := c.Conversation == conv
	previous := c.Conversation
	c.Conversation = conv
	a.Mu.Unlock()
	if already {
		return
	}
	a.persist()
	if previous != "" {
		a.journal("conversation %s: opencode opened another session (%s, was %s), without prior context",
			c.SpineKey(), conv, previous)
		return
	}
	a.journal("spawn %s: OpenCode session %s attached (%s)", c.SpineJob(), conv, source)
}

// conversationOf: OpenCode's session to resume ("": not known yet) — the
// attached one, otherwise the one the running first turn already wrote at the
// head of its output.
func (a *Agent) conversationOf(c *conversation) string {
	a.Mu.Lock()
	conv := c.Conversation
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

// acknowledgeBrief: the brief the launch prompt carries in full is delivered by that very
// prompt — its message is marked delivered, so the queue never hands it to the session a
// second time. The messages deposited after the prompt was written (the "joined" line)
// are not in it and stay queued.
func (a *Agent) acknowledgeBrief(job string, brief int64) {
	if brief <= 0 {
		return
	}
	turnspine.Acknowledge(&a.Core, job, []string{strconv.FormatInt(brief, 10)})
}
