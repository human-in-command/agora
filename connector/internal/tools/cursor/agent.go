package cursor

// The adapter of the CLI (`cursor-agent`). The connector starts it (`-p`,
// without interface) and declares the session itself
// (contract.DeclaredByConnector), BEFORE the first turn, under a provisional
// key: the spawn job, returned at once as the session key (the session enters the
// originating thread when the action returns). Each turn starts with the
// session's Odea identity (ODEA_SESSION_ID, ODEA_SESSION_CODE): `odea` works
// from the first turn. Cursor's `session_id`, which is used for resumes, is
// attached afterwards (attachment.go). A conversation only has a process for
// the duration of a turn: delivering to it means slipping the messages between two
// tools of its turn (agent_shim.go), or resuming it (`--resume`) with the messages
// as the prompt; ending it means killing the process tree of its
// turn if there is one, and never resuming it again. Nothing waits for the end of
// a turn in the machine's loop.
//
// Guard rails: never outside a git repository (the CLI indexes its directory and
// syncs it to Cursor's servers — measured on the profile of a Windows machine),
// nor in the home directory even if versioned; never outside a root confirmed in
// Odea, nor in a repository that is not ticked there (the box counts as the
// human's consent, and `--trust`). Each turn carries `--force` and
// `--approve-mcps` (bypass). `--trust` stays refused in the machine
// configuration.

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
	"agora/connector/internal/loginpilot"
	"agora/connector/internal/machine"
	"agora/connector/internal/mcpconf"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/shared/toolcompat"
)

// discardedEnv: what must not leak from the connector into a turn (another Odea
// identity, another Claude Code session, our own variables).
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF",
	"ODEA_REPO", "ODEA_ROLE", "ODEA_CURSOR_"}

// conversation: a conversation spawned by the connector (persisted). Key: its
// Odea session key — the job now, Cursor's session_id before. Conversation:
// Cursor's session_id, once attached.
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
	// the model of the spawn, reused on each turn, and the model of the last
	// finished turn (agora/session.model.read). No more modes; the `mode` field of an
	// old state (`ask`, `plan`) is no longer read, the conversation resumes as a full
	// agent on the next turn.
	Model     string `json:"model,omitempty"`
	TurnModel string `json:"turn_model,omitempty"`
	// the start of the turn in progress, the end of the last one, and the
	// cumulated tokens of the finished turns.
	TurnSince string        `json:"turn_since,omitempty"`
	TurnEnd   string        `json:"turn_end,omitempty"`
	Tokens    *cursorTokens `json:"tokens,omitempty"`
	turn      currentTurn   // the turn in progress, if there is one
	// awaitsFirst: declared, its first turn not finished yet (or not started
	// yet: the deliverer reads its polling as soon as it is declared). Not
	// persisted. A restarted connector sets it again if Persisted says a first turn
	// is still alive.
	awaitsFirst bool
	// Persisted: the turn in progress, read back after a restart.
	Persisted *persistedTurn `json:"persisted_turn,omitempty"`
	// ToAcknowledge: messages of a re-adopted resume turn, to acknowledge then remove.
	ToAcknowledge []string `json:"to_acknowledge,omitempty"`
}

// Agent: the adapter.
type Agent struct {
	contract.TurnReporter

	machine contract.Machine
	conf    *pyjson.Object
	goos    string
	// Replaceable by tests: the locations of the CLI, the git root of a directory
	// (main repository) and its working root (the worktree), the start of a turn,
	// the persisted state, `~/.cursor`, the home directory and that of the
	// attachments (attachment.go).
	candidates func() []string
	gitRoot    func(string) string
	workRoot   func(string) string
	start      func(argv []string, folder string, env []string) (currentTurn, error)
	// launchFile: the turn whose output goes into files (nil: demarrer, the
	// tests). offService: the command outside the service's group (nil: as is).
	// followStep: the wait between two probes of a re-adopted turn (0: one second).
	launchFile   func(argv []string, folder string, env []string, output, errs string) (currentTurn, error)
	offService   func(cmd []string, unit string) []string
	turnsFolder  string
	followStep   time.Duration
	fileState    string
	cursorFolder string
	home         string
	attachments  string
	declare      func(sig contract.Signal) (contract.Declared, error)
	sheet        func(sid int64, short bool) (string, error) // the short welcome sheet (prompt.go)
	trust        func(folder string) bool
	checked      func(repo string) bool // the repository's tick box

	// jobs: the monitoring of turns and the delivery attempts in progress
	// (inBackground). It writes the state and the attachments at the end of a turn; tests
	// wait for it before removing their directory.
	jobs sync.WaitGroup

	// the login state (connection.go), the reading of `status` (nil: the CLI; tests
	// replace it) and the login in progress.
	cxmu   sync.Mutex
	cx     cxState
	status func() ([]byte, error)
	proof  func() ([]byte, error) // `models`, asked when `status` cannot say (nil: the CLI)
	guard  loginpilot.Guard

	mu         sync.Mutex
	onPlan     func(provider, window string, resumed time.Time, detail string)
	convs      map[string]*conversation // by key
	byJob      map[string]*conversation
	number     int
	vmu        sync.Mutex
	version    versionCache
	deliveries deliveries.Deliveries

	// The model catalog (models.go): its reader (replaceable by tests) and its
	// cache.
	readModels    func(bin string) (string, error)
	mmu           sync.Mutex
	modelsRead    []contract.CatalogModel
	binaryModels  string
	modelsModTime time.Time
	modelsTriedAt time.Time

	// Journal: the service log, injected (nil: silent).
	Journal func(string)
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
	if conf == nil {
		conf = pyjson.New()
	}
	a := &Agent{machine: m, conf: conf, goos: m.Name(), gitRoot: machine.GitRoot,
		workRoot: machine.WorkRoot, start: startTurn,
		launchFile: startTurnOnFiles, offService: machine.OutsideService,
		turnsFolder:  filepath.Join(machine.Expand(state.StateDir()), "cursor-tours"),
		followStep:   time.Second,
		fileState:    filepath.Join(machine.Expand(state.StateDir()), "cursor_agent.json"),
		cursorFolder: cursorFolder(), home: machine.PersonalFolder(), attachments: CursorAttachments(),
		convs: map[string]*conversation{}, byJob: map[string]*conversation{}, Journal: journal,
		readModels: readCLIModels}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, os.Getenv("LOCALAPPDATA"), a.home)
		if p := machine.FindExecutable("cursor-agent"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.load()
	return a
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

// ApprovalJudge: contract.ApprovalJudge — discovery says "to approve" for a
// repository outside a confirmed root or not ticked; without a judge, no
// repository is considered approved.
func (a *Agent) ApprovalJudge() func(string) bool {
	return func(path string) bool { return a.approved(path) == nil }
}

// approved: the repository has the human's trust (confirmed root, and box
// ticked in Odea), otherwise the refusal, before any spawn or resume.
func (a *Agent) approved(repo string) error {
	a.mu.Lock()
	judge, checked := a.trust, a.checked
	a.mu.Unlock()
	if judge == nil || !judge(repo) {
		return contract.NewRefusal("project not approved for cursor-agent: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", repo)
	}
	if checked == nil || !checked(repo) {
		return contract.NewRefusal("%s — %s (cursor-agent)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
}

// AddFields: contract.DeclarationFields — the shell where the CLI runs its
// commands: PowerShell on Windows (measured on a Windows machine), where the
// welcome sheet only gives the `--fichier` form. No pid: the turn has not started
// yet when the session declares itself.
func (a *Agent) AddFields(contract.Signal) contract.ToolFields {
	if a.goos == "windows" {
		return contract.ToolFields{Shell: "powershell"}
	}
	return contract.ToolFields{}
}

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.mu.Lock()
	a.declare = f
	a.mu.Unlock()
}

// agentCandidates: where to look for the CLI — its launcher, never
// `versions\<v>\…` (spec §2). Outside Windows: assumed.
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

// LocalSession: a conversation this connector spawned, not ended.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !ConversationRe.MatchString(key) {
		return nil, &contract.No{Reason: "cursor-agent session without readable session_id"}
	}
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	if c == nil {
		return nil, &contract.No{Reason: "cursor-agent conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.Terminated {
		return nil, &contract.No{Reason: "cursor-agent conversation ended by Odea"}
	}
	s := &contract.LocalSession{Tool: AgentTool, Key: key, Folder: c.Folder}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s, nil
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
	if a.deliveries.De(s) != nil {
		return ""
	}
	return "no deliverer: conversation is handed over to the connector at spawn"
}

func (a *Agent) journal(format string, x ...any) {
	if a.Journal != nil {
		a.Journal("cursor-agent : " + fmt.Sprintf(format, x...))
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
		if c != nil && ConversationRe.MatchString(c.Key) {
			a.convs[c.Key] = c
			if c.Job != "" {
				a.byJob[c.Job] = c
			}
		}
	}
}

// persist: the known conversations (directory, repository, role, Odea number
// and code: nothing secret), for a restart of the connector.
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

// retain: a conversation with a known key, kept and persisted.
func (a *Agent) retain(c *conversation) {
	a.mu.Lock()
	a.convs[c.Key] = c
	if c.Job != "" {
		a.byJob[c.Job] = c
	}
	a.mu.Unlock()
	a.persist()
}

// -- spawn -------------------------------------------------------------------------------

// samePath: two equal paths (case-insensitive on Windows).
func (a *Agent) samePath(x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	if a.goos == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// chosenRepo: the MAIN repository of the requested directory (the one that is
// approved and names the session) and the working root where the session runs
// (the worktree, never moved up to the main repository), or the refusal (guard
// rail 2) — never outside a git repository, never the home directory nor a root,
// for either of them.
func (a *Agent) chosenRepo(folder string) (mainTree, work string, err error) {
	if folder != "" {
		mainTree, work = a.gitRoot(folder), a.workRoot(folder)
	}
	if mainTree == "" || work == "" {
		return "", "", contract.NewRefusal("never run cursor-agent outside a git project: %s is not in any project (the "+
			"CLI would index the folder and sync it to Cursor servers)", folder)
	}
	for _, r := range []string{mainTree, work} {
		if a.samePath(r, a.home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run cursor-agent on %s: the home directory or a root, "+
				"even if versioned, would include the entire profile", r)
		}
	}
	return mainTree, work, nil
}

// environment: that of a turn.
func (a *Agent) environment(extra map[string]string, role string, sup [][2]string) []string {
	return machine.LaunchEnv(os.Environ(), discardedEnv, extra, role, sup...)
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

// Launch: contract.Launches — the session declared under the job, then its first
// turn started with its Odea identity; returns without waiting for the end of
// the turn (followFirstTurn). Errors: *contract.Refusal, *contract.Failure.
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("cursor-agent not found on this machine")
	}
	// `racine`, where the session runs, is the working root (a worktree stays a
	// worktree); `principal` is judged.
	mainTree, root, err := a.chosenRepo(l.Folder)
	if err != nil {
		return nil, err
	}
	if err := a.approved(mainTree); err != nil {
		return nil, err
	}
	a.mu.Lock()
	declare := a.declare
	a.number++
	job := fmt.Sprintf("cursor-%d-%d", time.Now().Unix(), a.number)
	a.mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in -p mode)")
	}
	// The command is checked before declaring anything (the instruction already
	// within the limit).
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.goos)
	turn := Turn{Invite: instruction, Folder: root, Args: l.Args, Trust: true, Model: strings.TrimSpace(l.Model)}
	if _, _, err := AgentCommand(a.goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	if err := a.checkGlobalMCP(); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	mcpEnv, err := a.prepareMCP(root)
	if err != nil {
		return nil, contract.NewRefusal("project MCP in %s: %v", root, err)
	}
	c, d, err := a.declareLaunch(declare, job, root, l)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, cursor-agent not started: %v", err)
	}
	// the welcome and the instruction within the limit — the short welcome sheet,
	// then the brief cut with its pointer, if needed (logged).
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SID)
	}
	turn.Invite = prompt
	argv, sup, _ := AgentCommand(a.goos, bin, turn)
	sup = append(sup, identity(c)...)
	sup = append(sup, [2]string{"ODEA_CURSOR_JOB", job}, [2]string{turnKeyVar, job})
	sup = append(sup, mcpEnv...)
	a.tightenCursor() // at spawn, before the turn
	t, detached, err := a.launchProcess(argv, root, a.environment(l.Env, l.Role, sup), turnUnitName(c))
	if err != nil {
		// Declared, never started: ended, its polling will tell the deliverer.
		a.mu.Lock()
		c.Terminated, c.awaitsFirst = true, false
		a.mu.Unlock()
		a.persist()
		return nil, contract.NewFailure("cursor-agent failed to start: %v", err)
	}
	a.memorize(c, t, detached, true, nil)
	a.journal("launch %s: turn started in %s (session %d%s)", job, root, c.SID, launchChoice(turn))
	a.inBackground(func() { a.followFirstTurn(c, t) })
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "cursor-agent -p", SessionKey: job}, nil
}

// launchChoice: the requested model, for the log.
func launchChoice(t Turn) string {
	if t.Model != "" {
		return ", model " + t.Model
	}
	return ""
}

// declareLaunch: the conversation kept under the job (the deliverer looks
// for it as soon as it is declared), then declared; forgotten if the declaration
// fails.
func (a *Agent) declareLaunch(declare func(contract.Signal) (contract.Declared, error), job, root string,
	l contract.Launch) (*conversation, contract.Declared, error) {
	c := &conversation{Key: job, Job: job, Folder: root, Repository: strings.TrimSpace(l.Repository), Role: l.Role,
		Model: strings.TrimSpace(l.Model), awaitsFirst: true}
	a.retain(c)
	d, err := declare(contract.Signal{Tool: AgentTool, Key: job, Cwd: root, Repository: c.Repository, Role: c.Role,
		Source: "startup", Action: l.Action})
	if err != nil {
		a.mu.Lock()
		delete(a.convs, job)
		delete(a.byJob, job)
		a.mu.Unlock()
		a.persist()
		return nil, d, err
	}
	a.mu.Lock()
	c.SID, c.Code = d.SessionID, d.Code
	a.mu.Unlock()
	a.persist()
	a.journal("spawn %s declared (session %d); %s", job, d.SessionID, d.Wakeup)
	return c, d, nil
}

// identity: the Odea identity of a turn of the conversation.
func identity(c *conversation) [][2]string {
	out := [][2]string{{"ODEA_SESSION_ID", fmt.Sprint(c.SID)}}
	if c.Code != "" {
		out = append(out, [2]string{"ODEA_SESSION_CODE", c.Code})
	}
	return out
}

// followFirstTurn: the end of the first turn — Cursor's conversation attached
// (turn result, otherwise its sessionStart), then delivery restarted for what was
// waiting. Every failure goes to the log.
func (a *Agent) followFirstTurn(c *conversation, t currentTurn) {
	defer a.tightenCursor() // end of the first turn
	output, errTurn := t.Result()
	errs := t.Errors()
	a.mu.Lock()
	if c.turn == t {
		c.turn = nil
	}
	finished := c.Terminated
	a.mu.Unlock()
	defer func() {
		a.eraseTurn(c, t)
		a.mu.Lock()
		c.awaitsFirst = false
		a.mu.Unlock()
		if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
			l.restart()
		}
	}()
	if finished {
		forgetAttachment(a.attachments, c.Job)
		a.journal("spawn %s: ended during its first turn (%s)", c.Job, exitCode(errTurn))
		return
	}
	a.renderFirstTurn(c, output, errTurn, errs)
}

// renderFirstTurn: the result of a first turn (pipe or re-read file).
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string) {
	code := exitCode(errTurn)
	if errTurn == errProcessExited {
		code = "readopted"
	}
	a.noteTokens(c, output)
	conv, text, err := readResult(output)
	if err == nil {
		a.attach(c, conv, "first turn result")
		a.noteModel(c, text)
		a.journal("launch %s: first turn completed (%s, conversation %s, %s)", c.Job, code, conv, a.saidReply(c, text))
		return
	}
	err = withErrors(fmt.Errorf("%v (%s)", err, code), errs)
	a.reportPlanExhausted(err.Error(), output, errs)
	if contract.ModelGone(err.Error()) {
		a.journal("spawn %s: first turn failed, model gone: %v", c.Job, contract.JournalCause(err.Error()))
		a.TurnGaveUp(c.Key, true, err.Error())
	} else if a.conversationOf(c) != "" {
		a.journal("spawn %s: first turn failed, conversation resumable: %v", c.Job, contract.JournalCause(err.Error()))
		a.TurnFailed(c.Key, true, err.Error())
	} else {
		a.journal("spawn %s: first turn failed, no conversation to resume: %v", c.Job, contract.JournalCause(err.Error()))
		a.TurnGaveUp(c.Key, true, err.Error())
	}
}

// attach: Cursor's session_id of the conversation, persisted.
func (a *Agent) attach(c *conversation, conv, source string) {
	a.mu.Lock()
	already := c.Conversation == conv
	c.Conversation = conv
	a.mu.Unlock()
	forgetAttachment(a.attachments, c.Job)
	if already {
		return
	}
	a.persist()
	a.journal("spawn %s: Cursor conversation %s attached (%s)", c.Job, conv, source)
}

// conversationOf: Cursor's session_id to resume ("": not known yet) — the
// attached one, the key itself for older sessions, otherwise the one the turn's
// sessionStart noted.
func (a *Agent) conversationOf(c *conversation) string {
	a.mu.Lock()
	conv, key, job := c.Conversation, c.Key, c.Job
	a.mu.Unlock()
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

// -- end ---------------------------------------------------------------------------------

func done(t currentTurn) bool {
	select {
	case <-t.Finished():
		return true
	default:
		return false
	}
}

// Terminate: contract.Terminates — by the spawn job or the session key.
func (a *Agent) Terminate(launched map[string]any) (string, error) {
	job, _ := launched["job"].(string)
	key, _ := launched["session_key"].(string)
	a.mu.Lock()
	c := a.byJob[job]
	if c == nil && key != "" {
		c = a.convs[key]
	}
	if c == nil {
		a.mu.Unlock()
		if ConversationRe.MatchString(key) {
			a.retain(&conversation{Key: key, Terminated: true})
			return "conversation " + key + ": no turn in progress, will not resume", nil
		}
		return "", contract.NewRefusal("spawn %s unknown to this connector", pyjson.Str(launched["job"]))
	}
	name := c.Key
	if name == "" {
		name = c.Job
	}
	if c.Terminated {
		a.mu.Unlock()
		return "conversation " + name + ": already ended, nothing to stop", nil
	}
	c.Terminated = true
	t := c.turn
	ev := c.Persisted
	a.mu.Unlock()
	a.persist()
	forgetAttachment(a.attachments, c.Job)
	// The process itself, not only the observed end of the turn: it can be late on
	// a process that has already exited (observed on a Windows machine). A zombie
	// still answers kill 0 (measured): Active tells the real state, and the stop only
	// speaks of a turn in progress if the process is running.
	if t != nil && !done(t) && t.Active() {
		if err := t.Stop(); err != nil {
			return "", contract.NewFailure("cannot stop turn for %s: %v", name, err)
		}
		a.eraseTurn(c, t)
		return "conversation " + name + ": running turn stopped (process tree), will not resume", nil
	}
	// Re-adopted turn: no more *exec.Cmd, the persisted pid is still alive.
	if ev != nil && a.alive(ev.PID, ev.Start) {
		if err := stopPid(ev.PID); err != nil {
			return "", contract.NewFailure("cannot stop turn for %s: %v", name, err)
		}
		a.concludeTurn(c)
		return "conversation " + name + ": running turn stopped (process tree), will not resume", nil
	}
	a.concludeTurn(c)
	return "conversation " + name + ": turn already finished, no process to stop; will not resume", nil
}

// -- delivery ----------------------------------------------------------------------------

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil || c.Terminated {
		return nil, contract.NewRefusal("cursor-agent conversation unknown or ended")
	}
	l := &agentDelivery{tool: a, key: s.Key}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	} else if s.WithSessionID {
		l.sid = s.SessionID
	}
	g := a.deliveries.Keep(s.Key, l)
	if la, ok := g.(*agentDelivery); ok {
		la.resumeAcks()
	}
	return g, nil
}

type entry struct {
	id     string
	thread string // the pointer of a cut message
	text   string
}

type agentDelivery struct {
	tool *Agent
	key  string

	mu             sync.Mutex
	sid            int64
	file           []entry
	handed         []handedBatch // given to the turn's hook, not confirmed yet (agent_shim.go)
	hands          int
	entered        []string
	inProgress     bool
	restartPending bool // a wake-up arrived during a delivery turn: it is not lost
	closed         bool
	failures       int
	next           time.Time
}

func (l *agentDelivery) Deliver(text string, msg map[string]any) error {
	id, thread := "", ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			id = pyjson.Str(v)
		}
		if v, ok := msg["fil"]; ok && pyjson.Truthy(v) {
			thread = pyjson.Str(v)
		}
	}
	if id != "" && l.tool.alreadyAcked(l.key, id) {
		l.mu.Lock()
		l.entered = append(l.entered, id)
		l.mu.Unlock()
		l.tool.removeAck(l.key, id)
		return nil
	}
	l.mu.Lock()
	for _, e := range l.file {
		if id != "" && e.id == id {
			l.mu.Unlock()
			return nil
		}
	}
	for _, e := range l.entered {
		if id != "" && e == id {
			l.mu.Unlock()
			return nil
		}
	}
	l.file = append(l.file, entry{id, thread, text})
	l.mu.Unlock()
	l.restart()
	return nil
}

// inBackground: work of the agent outside the call that triggered it, counted in
// a.travaux.
func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

// restart: a delivery attempt, in the background.
func (l *agentDelivery) restart() { l.tool.inBackground(l.push) }

// push: a resume turn for what is waiting, if there is not one already. The
// batch is what fits within the limit (batchThatFits); the rest waits at the head of
// the queue for the next turn, and only what went out is acknowledged.
func (l *agentDelivery) push() {
	l.mu.Lock()
	if l.inProgress {
		// A delivery turn is in flight: it may have seen "first turn in progress" just
		// before the latter finished. This wake-up (the end of the first turn, a new
		// message) is entrusted to it, so that it retries when it ends rather than after
		// resumeWait.
		l.restartPending = true
		l.mu.Unlock()
		return
	}
	l.reclaimLocked(time.Now())
	if l.closed || len(l.file) == 0 || time.Now().Before(l.next) {
		l.mu.Unlock()
		return
	}
	l.restartPending = false
	batch, waits, note := batchThatFits(l.file, batchBudget(l.tool.goos), l.tool.goos)
	l.file = waits
	l.inProgress = true
	l.mu.Unlock()
	if note != "" {
		l.tool.journal("conversation %s : %s", l.key, note)
	}
	r := l.turn(batch)
	ok := r != turnFailed && r != turnWaiting
	l.mu.Lock()
	l.inProgress = false
	if r == turnWaiting && !l.closed {
		// The first turn is still running: the batch waits for its end (which restarts
		// delivery), and a new attempt without penalty just in case.
		l.file = append(batch, l.file...)
		time.AfterFunc(resumeWait, l.push)
		if l.restartPending {
			l.restartPending = false
			l.restart()
		}
	} else if !ok && !l.closed {
		l.file = append(batch, l.file...)
		l.failures++
		d := 30 * time.Second << min(l.failures-1, 5)
		d = min(d, 10*time.Minute)
		l.next = time.Now().Add(d)
		time.AfterFunc(d, l.push)
	} else if r == turnEntered {
		l.failures, l.next = 0, time.Time{}
		for _, e := range batch {
			if e.id != "" {
				l.entered = append(l.entered, e.id)
			}
		}
	}
	l.reclaimLocked(time.Now())
	rest := len(l.file) > 0 && ok
	l.mu.Unlock()
	if rest {
		l.restart()
	}
}

// What becomes of a batch.
const (
	turnFailed  = iota // put back in the queue, new attempt later
	turnEntered        // entered: acknowledged
	turnAbandon        // the conversation is ended: the batch is dropped, without acknowledgement
	turnWaiting        // a turn of the conversation is already running: put back in the queue, without failure
)

// resumeWait: the new attempt of a batch waiting for the end of a turn.
var resumeWait = 5 * time.Second

// turn: a resume turn with this batch.
func (l *agentDelivery) turn(batch []entry) int {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return turnAbandon
	}
	if a.turnBusy(c) {
		a.mu.Unlock()
		return turnWaiting
	}
	folder, role := c.Folder, c.Role
	a.mu.Unlock()
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.journal("conversation %s: cannot resume, no Cursor conversation attached", l.key)
		a.TurnFailed(l.key, false, "cannot resume, no Cursor conversation attached")
		return turnFailed
	}
	a.mu.Lock()
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = l.SessionID()
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: cursor-agent not found, delivery deferred", l.key)
		a.TurnFailed(l.key, false, "cursor-agent not found, delivery deferred")
		return turnFailed
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	if err := a.approved(mainTree); err != nil {
		a.journal("conversation %s: resume deferred, %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	argv, sup, err := AgentCommand(a.goos, bin, Turn{Invite: strings.Join(parts, "\n\n"), Folder: folder,
		Resumption: resumed, Args: a.confArgs(), Trust: true, Model: id.Model})
	if err != nil {
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	if err := a.checkGlobalMCP(); err != nil {
		a.journal("conversation %s: %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	mcpEnv, err := a.prepareMCP(folder)
	if err != nil {
		a.journal("conversation %s: project MCP failed (%v)", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	sup = append(sup, identity(&id)...)
	sup = append(sup, [2]string{turnKeyVar, l.key})
	sup = append(sup, mcpEnv...)
	t, detached, err := a.launchProcess(argv, folder, a.environment(a.confEnv(), role, sup), turnUnitName(c))
	if err != nil {
		a.journal("conversation %s: resume failed (%v)", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	defer a.tightenCursor() // end of the resume turn
	a.mu.Lock()
	if c.turn != nil || c.Terminated {
		// Ended, or another turn started in the meantime: this one stops.
		a.mu.Unlock()
		_ = t.Stop()
		abandonFiles(t)
		return turnWaiting
	}
	a.mu.Unlock()
	var ids []string
	for _, e := range batch {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	a.memorize(c, t, detached, false, ids)
	defer a.eraseTurn(c, t)
	a.journal("conversation %s: resume turn started (conversation %s)", l.key, resumed)
	output, errTurn := t.Result()
	code := exitCode(errTurn)
	a.mu.Lock()
	if c.turn == t {
		c.turn = nil
	}
	finished := c.Terminated
	a.mu.Unlock()
	if finished {
		a.journal("conversation %s: resume turn finished (%s, conversation %s)", l.key, code, resumed)
		return turnAbandon
	}
	a.noteTokens(c, output)
	_, text, err := readResult(output)
	if err != nil {
		errs := t.Errors()
		err = withErrors(fmt.Errorf("%v (%s)", err, code), errs)
		outOfCredit := a.reportPlanExhausted(err.Error(), output, errs)
		a.journal("conversation %s: resume turn failed (%s, conversation %s), %d message(s) requeued: %v",
			l.key, code, resumed, len(batch), contract.JournalCause(err.Error()))
		if contract.ModelGone(err.Error()) {
			// the provider withdrew the model: no retry — the batch is dropped
			// (turnAbandon), the session state says what to do
			a.TurnGaveUp(l.key, false, err.Error())
			return turnAbandon
		}
		if !outOfCredit {
			a.TurnFailed(l.key, false, err.Error())
		}
		return turnFailed
	}
	a.noteModel(c, text)
	a.journal("conversation %s: resume turn completed (%s, conversation %s, %s)", l.key, code, resumed, a.saidReply(c, text))
	a.TurnSucceeded(l.key)
	return turnEntered
}

// Entered: the messages that entered since the last call.
func (l *agentDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.entered
	l.entered = nil
	return out
}

// Pulse: ended by Odea (end decided), or gone from `~/.cursor/chats`.
func (l *agentDelivery) Pulse() (bool, string, bool) {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	finished := c == nil || c.Terminated
	inTurn := !finished && a.turnBusy(c)
	a.mu.Unlock()
	if finished {
		return false, "conversation " + l.key + " ended by Odea", true
	}
	conv := a.conversationOf(c)
	if conv == "" {
		if inTurn {
			return true, "first turn in progress", false
		}
		return false, "spawn " + l.key + ": first turn ended without a Cursor conversation to resume", false
	}
	chats := filepath.Join(a.cursorFolder, "chats")
	e, err := os.ReadDir(chats)
	if err != nil {
		return true, "~/.cursor/chats unreadable: conversation assumed alive", false
	}
	for _, x := range e {
		if x.IsDir() && machine.IsDir(filepath.Join(chats, x.Name(), conv)) {
			return true, "conversation resumed by connector on each message", false
		}
	}
	if inTurn {
		return true, "first turn in progress", false
	}
	return false, "conversation " + conv + " missing from ~/.cursor/chats", false
}

func (l *agentDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

func (l *agentDelivery) Detail() string {
	return "by the machine connector: during a turn, between two tools (postToolUse hook); " +
		"otherwise each message batch resumes the conversation (cursor-agent -p --resume)"
}

func (l *agentDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

func (l *agentDelivery) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.tool.deliveries.Forget(l.key, l)
	return nil
}

// OnPlanExhausted: contract.ReportsExhaustedPlan — callback invoked when a turn
// fails on an exhausted Cursor plan, quota, or HTTP 429.
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.mu.Lock()
	a.onPlan = fn
	a.mu.Unlock()
}

// reportPlanExhausted: if the turn error or outputs carry a sign of an
// exhausted Cursor plan or quota, reports it to Odea at once and returns true.
func (a *Agent) reportPlanExhausted(errMsg, output, errs string) bool {
	if !OutOfCreditSign(errMsg) && !OutOfCreditSign(output) && !OutOfCreditSign(errs) {
		return false
	}
	a.mu.Lock()
	cb := a.onPlan
	a.mu.Unlock()
	if cb != nil {
		detail := errMsg
		if !OutOfCreditSign(detail) {
			if OutOfCreditSign(errs) {
				detail = endErrors(errs)
			} else {
				detail = summary(output, "429")
			}
		}
		cb(Provider, "cycle", time.Time{}, contract.Prefix(summary(detail, "429"), 120))
	}
	return true
}

var _ contract.ReportsExhaustedPlan = (*Agent)(nil)
