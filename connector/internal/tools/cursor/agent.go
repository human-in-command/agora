package cursor

// The adapter of the CLI (`cursor-agent`). The connector starts it (`-p`,
// `--output-format json`), declares the session to Odea before its first
// turn, and resumes the conversation on each message batch (`--resume`).

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/loginpilot"
	"agora/connector/internal/machine"
	"agora/connector/internal/mcpconf"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
	"agora/shared/toolcompat"
)

// discardedEnv: what must not leak from the connector into a turn (another Odea
// session's identity, another tool's variables).
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF",
	"ODEA_CURSOR_TURN", "ODEA_CURSOR_JOB"}

// conversation: a conversation spawned by the connector (persisted). Key is
// the spawn job; Conversation is Cursor's own session_id, read from a turn's
// result or its sessionStart attachment. The shared state is the embedded
// turnspine.Record (same JSON tags as every tool, so a state file written by
// an older connector is read and continued); cursor adds its own fields.
type conversation struct {
	turnspine.Record
	Conversation string        `json:"conversation,omitempty"` // Cursor's session_id
	Tokens       *cursorTokens `json:"tokens,omitempty"`
}

// Agent: the cursor-agent adapter — the embedded turnspine.Core is the shared
// agent core; cursor adds its own (login state, model catalog, MCP, attachments).
type Agent struct {
	turnspine.Core[*conversation]

	// Replaceable by tests: the login state (connection.go), the reading of
	// `status` (nil: the CLI) and the login in progress.
	cxmu   sync.Mutex
	cx     cxState
	status func() ([]byte, error)
	proof  func() ([]byte, error) // `models`, asked when `status` cannot say (nil: the CLI)
	guard  loginpilot.Guard
	sheet  func(sid int64, short bool) (string, error) // the short welcome sheet (prompt.go)

	cursorFolder string
	attachments  string

	vmu     sync.Mutex
	version versionCache

	// The model catalog (models.go): its reader (replaceable by tests) and its cache.
	readModels    func(bin string) (string, error)
	mmu           sync.Mutex
	modelsRead    []contract.CatalogModel
	binaryModels  string
	modelsModTime time.Time
	modelsTriedAt time.Time

	// allowedGlobals: machine-wide MCP servers allowed in `~/.cursor/mcp.json`
	// (wired via contract.GlobalMCPPolicy).
	allowedGlobals []string
	// mcpHelper: a headersHelper (nil: mcpconf.RunHelper). Replaceable by tests.
	// Its output must never be logged.
	mcpHelper mcpconf.HelperFunc
}

// NewAgent: the adapter of the CLI. `conf`: its section of the machine
// configuration (nil: defaults).
func NewAgent(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	a := &Agent{
		Core:         turnspine.NewCore[*conversation](AgentTool, m, conf, journal),
		readModels:   readCLIModels,
		cursorFolder: cursorFolder(),
		attachments:  CursorAttachments(),
	}
	st := state.StateDir()
	a.Home = machine.PersonalFolder()
	a.TurnsFolder = filepath.Join(machine.Expand(st), "cursor-tours")
	a.FileState = filepath.Join(machine.Expand(st), "cursor_agent.json")
	a.KeyRe = ConversationRe
	a.Discarded = discardedEnv
	// AgentCommand already builds the fixed powershell call on Windows: no
	// further wrapping. GitRoot, WorkRoot, Start, LaunchFile, OffService and
	// FollowStep come from NewCore.
	a.Wrap = func(argv []string, _ *[]string) []string { return argv }
	a.Candidates = func() []string {
		c := agentCandidates(a.Goos, os.Getenv("LOCALAPPDATA"), a.Home)
		if p := machine.FindExecutable("cursor-agent"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.wire()
	a.Load()
	return a
}

// wire: the cursor hooks of the shared base (the only parts that differ).
func (a *Agent) wire() {
	a.NewConv = a.newConv
	a.CollectFacts = a.collectFacts
	a.Resumable = a.resumable
	a.PrepareTurn = a.prepareTurn
	a.QuotaReport = a.quotaReportHook
	a.AfterTurn = func(c *conversation) { a.tightenCursor() } // end of every turn
	a.AfterFirst = func(c *conversation) {
		forgetAttachment(a.attachments, c.SpineJob())
	}
}

func (*Agent) Name() string      { return AgentTool }
func (*Agent) ShortName() string { return AgentTool }
func (*Agent) Label() string     { return "Cursor (cursor-agent)" }

// TestedRange declares the inclusive calendar-SemVer range of cursor-agent CLI
// versions tested with this adapter.
func (*Agent) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "2026.5.0", Max: "2026.12.31"}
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

// ApprovalJudge: contract.ApprovalJudge — discovery says "to approve" for a
// repository outside a confirmed root or not ticked; without a judge, no
// repository is considered approved.
func (a *Agent) ApprovalJudge() func(string) bool {
	return func(path string) bool { return a.approved(path) == nil }
}

// approved: the repository has the human's trust (confirmed root, and box
// ticked in Odea), otherwise the refusal, before any spawn or resume.
func (a *Agent) approved(repo string) error {
	return turnspine.Approved(&a.Core, repo)
}

// AddFields: contract.DeclarationFields — the shell where the CLI runs its
// commands: PowerShell on Windows (measured on a Windows machine), where the
// welcome sheet only gives the `--fichier` form. No pid: the turn has not started
// yet when the session declares itself.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields {
	if a.Goos == "windows" {
		return contract.ToolFields{Shell: "powershell"}
	}
	return contract.ToolFields{}
}

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Declare = f
}

// agentCandidates: where to look for the CLI — its launcher, never
// `versions\\<v>\\…` (spec §2). Outside Windows: assumed.
func agentCandidates(goos, localAppData, home string) []string {
	if goos == "windows" {
		if localAppData == "" {
			return nil
		}
		return []string{joinPath(goos, localAppData, "cursor-agent", "cursor-agent.cmd")}
	}
	if home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".local", "bin", "cursor-agent")}
}

// binary: the CLI, resolved each time (`binaire` configuration, otherwise the
// known locations).
func (a *Agent) binary(conf string) string {
	return turnspine.Binary(&a.Core, conf)
}

// DetectInstallation: the CLI and its version (`--version`); absent: nil,
// without error.
func (a *Agent) DetectInstallation() (*contract.Installation, error) {
	b := a.binary("")
	if b == "" {
		return nil, nil
	}
	inst := &contract.Installation{Tool: AgentTool, Binary: b}
	a.vmu.Lock()
	v := a.version.read(b, func() string { return versionOf(b) })
	a.vmu.Unlock()
	if v != "" {
		inst.Version, inst.SourceVersion = v, "cursor-agent --version"
	}
	return inst, nil
}

// LocalSession: a conversation this connector spawned, not ended — the shared
// base, under the cursor name.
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
		"agora/host.session.spawn": {Via: "cursor-agent -p --output-format json --workspace <repo>, declared by the " +
			"connector before its first turn (key: the spawn job)", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "one cursor-agent -p --resume <session_id> turn per batch of messages; during a " +
			"turn, between two tools (postToolUse hook → additional_context)",
			Reliability: contract.Assumed},
		"agora/session.terminate": {Via: "current turn process tree killed, no more resumes", Reliability: contract.Assumed},
		"agora/session.model.read": {Via: "\"Auto routed to …\" from a turn result, otherwise the spawn model",
			Reliability: contract.Observed},
		"agora/session.busy.read": {Via: "the cursor-agent turn started by the connector is still running (tracked process)",
			Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a turn started by the connector, idle between turns; " +
			"no permission wait in -p mode", Reliability: contract.Observed},
		"agora/session.tokens.read": {Via: "usage from each turn result, summed over the conversation; model requests " +
			"not counted", Reliability: contract.Observed},
		"agora/session.context.read": {Via: "cumulative usage from turn results", Reliability: contract.Observed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "no on-demand compaction known",
		"agora/host.sessions.list":      "only conversations spawned by the connector are tracked",
	}
}

// LaunchCondition: contract.Launches.
func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "cursor-agent not found on this machine"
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

// journal: the service log, under the cursor name.
func (a *Agent) journal(format string, x ...any) { a.SpineJournal(format, x...) }

// OnPlanExhausted: contract.ReportsExhaustedPlan — callback invoked when a turn
// fails on an exhausted Cursor plan, quota, or HTTP 429 (wired as the base's
// OnPlan; the QuotaReport hook decides).
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.Mu.Lock()
	a.OnPlan = fn
	a.Mu.Unlock()
}

// -- persisted state (the shared base) ------------------------------------------------------

func (a *Agent) persist() { a.Persist() }

// Used by the model-catalog reads and the turn environment.
func (a *Agent) confEnv() map[string]string { return turnspine.ConfEnv(&a.Core) }
func (a *Agent) confArgs() []string         { return turnspine.ConfArgs(&a.Core) }

// -- spawn -------------------------------------------------------------------------------

// Launch: contract.Launches — the cursor-only prelude (the prompt within the
// limit, the command checked, the MCP, the job); the declare, launch, follow,
// fold and termination run in the shared base (tools/turnspine).
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("cursor-agent not found on this machine")
	}
	// `racine`, where the session runs, is the working root (a worktree stays a
	// worktree); `principal` is judged.
	mainTree, root, err := turnspine.ChosenRepo(&a.Core, l.Folder)
	if err != nil {
		return nil, err
	}
	if err := a.approved(mainTree); err != nil {
		return nil, err
	}
	a.Mu.Lock()
	declare := a.Declare
	a.Number++
	job := fmt.Sprintf("cursor-%d-%d", time.Now().Unix(), a.Number)
	a.Mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in -p mode)")
	}
	// The command is checked before declaring anything (the instruction already
	// within the limit).
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.Goos)
	turn := Turn{Invite: instruction, Folder: root, Args: l.Args, Trust: true, Model: strings.TrimSpace(l.Model)}
	if _, _, err := AgentCommand(a.Goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	if err := a.checkGlobalMCP(); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	mcpEnv, err := a.prepareMCP(root)
	if err != nil {
		return nil, contract.NewRefusal("project MCP in %s: %v", root, err)
	}
	c, d, err := turnspine.DeclareLaunch(&a.Core, job, root, l, strings.TrimSpace(l.Model), "")
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, cursor-agent not started: %v", err)
	}
	// the welcome and the instruction within the limit — the short welcome sheet,
	// then the brief cut with its pointer, if needed (logged).
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SpineSID()) }, l.Instruction, resend, a.Goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SpineSID())
	}
	turn.Invite = prompt
	argv, sup, _ := AgentCommand(a.Goos, bin, turn)
	sup = append(sup, turnspine.Identity(c)...)
	sup = append(sup, [2]string{"ODEA_CURSOR_JOB", job}, [2]string{turnKeyVar, job})
	sup = append(sup, mcpEnv...)
	a.tightenCursor() // at spawn, before the turn
	if _, err := turnspine.LaunchTurn(&a.Core, c, argv, root, a.turnEnv(l.Env, l.Role, sup), ""); err != nil {
		return nil, err
	}
	a.journal("launch %s: turn started in %s (session %d%s)", job, root, c.SpineSID(), launchChoice(turn))
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "cursor-agent -p", SessionKey: job}, nil
}

// turnEnv: that of a turn.
func (a *Agent) turnEnv(extra map[string]string, role string, sup [][2]string) []string {
	if len(extra) == 0 {
		extra = a.confEnv()
	}
	return turnspine.TurnEnv(&a.Core, extra, role, sup...)
}

// launchChoice: the requested model, for the log.
func launchChoice(t Turn) string {
	if t.Model != "" {
		return ", model " + t.Model
	}
	return ""
}

// Terminate: contract.Terminates — the shared base, under the cursor name.
func (a *Agent) Terminate(launched map[string]any) (string, error) {
	return turnspine.Terminate(&a.Core, launched)
}

// attach: Cursor's session_id of the conversation, persisted.
func (a *Agent) attach(c *conversation, conv, source string) {
	a.Mu.Lock()
	already := c.Conversation == conv
	c.Conversation = conv
	a.Mu.Unlock()
	forgetAttachment(a.attachments, c.SpineJob())
	if already {
		return
	}
	a.persist()
	a.journal("spawn %s: Cursor conversation %s attached (%s)", c.SpineJob(), conv, source)
}

// conversationOf: Cursor's session_id to resume ("": not known yet) — the
// attached one, the key itself for older sessions, otherwise the one the turn's
// sessionStart noted (attachment).
func (a *Agent) conversationOf(c *conversation) string {
	if c == nil {
		return ""
	}
	a.Mu.Lock()
	conv, key, job := c.Conversation, c.SpineKey(), c.SpineJob()
	a.Mu.Unlock()
	if conv != "" {
		return conv
	}
	if key != job {
		return key
	}
	if conv = readAttachment(a.attachments, job); conv != "" {
		a.attach(c, conv, "turn sessionStart")
	}
	return conv
}
