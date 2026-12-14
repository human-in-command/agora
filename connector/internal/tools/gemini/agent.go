package gemini

// The Gemini adapter, through Antigravity CLI (`agy`), with the owner's Google AI
// Ultra subscription (OAuth login of the account, never an API key:
// `~/.gemini/antigravity-cli/antigravity-oauth-token`, mode 600, which this
// package never reads). The connector holds one `agy acp` server per conversation
// (through a detached relay outside the service on Linux) and declares the session
// itself (`contract.DeclaredByConnector`), BEFORE the first turn, under a
// provisional key: the spawn job. Each server starts with the session's Odea
// identity (`ODEA_SESSION_ID`, `ODEA_SESSION_CODE`, `ODEA_GEMINI_JOB`). agy
// acp's `sessionId` is attached at `session/new`; delivering means sending
// `session/prompt` (or injecting in the middle of a turn through the
// `PostInvocation` hook; `session/resume` if the server had to restart); ending
// means stopping the `agy acp` server and its tree, and never resuming it again.
//
// Guard rails, those of cursor-agent: never outside a git repository, nor in the
// home directory even if versioned; never outside a root confirmed in Odea, nor
// in a repository that is not ticked there (the box counts as the human's
// consent). Each session carries `--dangerously-skip-permissions` (the human's
// decision: full bypass, like the other spawned tools). Linux and macOS only: on
// Windows, the tool is not detected.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/machine"
	"agora/connector/internal/mcpconf"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/shared/toolcompat"
)

// discardedEnv: what must not leak from the connector into a turn (another Odea
// identity, another Claude Code session, our own variables).
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF",
	"ODEA_REPO", "ODEA_ROLE", "ODEA_GEMINI_"}

// conversation: a conversation spawned by the connector (persisted). Key: its
// Odea session key — the spawn job. Conversation: agy's `conversation_id`, once
// attached.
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
	TurnSince   string        `json:"turn_since,omitempty"`
	TurnEnd     string        `json:"turn_end,omitempty"`
	TurnEndStep *int          `json:"turn_end_step,omitempty"`
	Tokens      *geminiTokens `json:"tokens,omitempty"`
	// LastConfirmedStep: the last step_index confirmed by a return of
	// session/prompt; transcript steps above it are counted live in
	// ReadTokens (in flight) until then.
	LastConfirmedStep *int `json:"last_confirmed_step,omitempty"`
	// inFlightSteps: transcript steps observed above the confirmed floor,
	// accumulated across reads so a turn longer than the 128 KiB read tail
	// never loses its early steps. In memory only (unexported: not
	// persisted); purged at or below the floor at each session/prompt
	// return. Guarded by Agent.mu.
	inFlightSteps map[int]geminiStepTokens
	// reportedFloor: the highest totals ever returned by ReadTokens;
	// ReadTokens never returns less per counter (monotone, rule 5) even if
	// the transcript is truncated. In memory only. Guarded by Agent.mu.
	reportedFloor contract.Tokens
	// the `agy acp` server held for this conversation, the state of its in-flight
	// prompt, and its detached relay persisted on disk.
	acp             acpEngine
	inACPTurn       bool
	promptIDACP     int64
	lastACPPromptID int64
	acpStepBefore   int
	acpMessages     []string
	ACPRelay        *persistedACPRelay `json:"acp_relay,omitempty"`
	// delivery to this conversation is blocked by a definitive refusal of the guard
	// rail (never gemini outside a git repository…) — the reason and since when, to
	// say it once and report it instead of replaying the refusal at each attempt.
	BlockedBy    string `json:"blocked_by,omitempty"`
	BlockedSince string `json:"blocked_since,omitempty"`
	// awaitsFirst: declared, its first turn not finished yet (or not started
	// yet: the deliverer reads its polling as soon as it is declared). Not
	// persisted. A restarted connector sets it again if ACPRelay says a first turn
	// is still alive.
	awaitsFirst bool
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
	// (main repository) and its working root (the worktree), the persisted state,
	// agy's conversation directory and the home directory.
	candidates func() []string
	gitRoot    func(string) string
	workRoot   func(string) string
	// buildACP: replaces the real start of `agy acp` in unit tests (nil in
	// production: `startRealACP` holds the session through ACP).
	buildACP           func(cfg acpConfig) (acpEngine, error)
	offService         func(cmd []string, unit string) []string
	enginesFolder      string
	fileState          string
	convsFolder        string
	configFolder       string
	home               string
	declare            func(sig contract.Signal) (contract.Declared, error)
	sheet              func(sid int64, short bool) (string, error) // the short welcome sheet (prompt.go)
	trust              func(folder string) bool
	checked            func(repo string) bool // the repository's tick box
	clock              func() time.Time       // nil: time.Now (unit tests)
	hasBackgroundChild func(enginePID int, convID string, allowPTYFallback bool) bool

	// jobs: the monitoring of turns and the delivery attempts in progress
	// (inBackground). It writes the state and the attachments at the end of a turn; tests
	// wait for it before removing their directory.
	jobs sync.WaitGroup

	mu         sync.Mutex
	convs      map[string]*conversation // by key
	byJob      map[string]*conversation
	acpLocks   map[string]*sync.Mutex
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
	// immediately reports a 429 / exhausted Google quota to the server.
	onPlan func(provider, window string, resumed time.Time, detail string)
	// allowedGlobals: machine-wide MCP servers allowed in
	// `~/.gemini/config/mcp_config.json` (wired via contract.GlobalMCPPolicy).
	allowedGlobals []string
	// mcpHelper: runs a `.mcp.json` headersHelper (nil: mcpconf.RunHelper).
	// Replaceable in tests. Its output must never be logged.
	mcpHelper mcpconf.HelperFunc
}

// OnPlanExhausted: plugs in the callback called on a Google 429.
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.mu.Lock()
	a.onPlan = fn
	a.mu.Unlock()
}

// OutOfCreditSign: does the error of a Gemini turn carry a sign of an
// exhausted quota or rate limit? Pure.
func OutOfCreditSign(output string) bool {
	s := strings.ToLower(output)
	for _, m := range []string{
		"resource_exhausted",
		"quota exceeded",
		"usage limit",
		"rate limit",
		"http 429",
		"status 429",
		"code 429",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// New: the agy adapter. `conf`: its section of the machine configuration
// (nil: defaults).
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	if conf == nil {
		conf = pyjson.New()
	}
	a := &Agent{machine: m, conf: conf, goos: m.Name(), gitRoot: machine.GitRoot,
		workRoot:      machine.WorkRoot,
		offService:    machine.OutsideService,
		enginesFolder: filepath.Join(machine.Expand(state.StateDir()), "gemini-moteurs"),
		fileState:     filepath.Join(machine.Expand(state.StateDir()), "gemini_agy.json"),
		convsFolder:   ConversationsFolder(machine.PersonalFolder()),
		configFolder:  filepath.Join(machine.PersonalFolder(), ".gemini", "config"),
		home:          machine.PersonalFolder(),
		convs:         map[string]*conversation{}, byJob: map[string]*conversation{}, Journal: journal,
		readModels: readCLIModels}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, a.home)
		if p := machine.FindExecutable("agy"); p != "" && a.goos != "windows" {
			c = append(c, p)
		}
		return c
	}
	a.load()
	return a
}

func (*Agent) Name() string      { return Tool }
func (*Agent) ShortName() string { return Tool }
func (*Agent) Label() string     { return "Gemini (Antigravity CLI)" }

// TestedRange declares the inclusive SemVer range of Antigravity CLI versions
// tested with this adapter.
func (*Agent) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "1.5.0", Max: "1.99.99"}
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
		return contract.NewRefusal("project not approved for gemini: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", repo)
	}
	if checked == nil || !checked(repo) {
		return contract.NewRefusal("%s — %s (gemini)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
}

// AddFields: contract.DeclarationFields — nothing more (no pid: the turn has
// not started yet when the session declares itself).
func (a *Agent) AddFields(contract.Signal) contract.ToolFields { return contract.ToolFields{} }

// WireDeclaration: contract.DeclaredByConnector.
func (a *Agent) WireDeclaration(f func(sig contract.Signal) (contract.Declared, error)) {
	a.mu.Lock()
	a.declare = f
	a.mu.Unlock()
}

// agentCandidates: where agy's installer puts it (`~/.local/bin/agy`). Never on
// Windows (not ported).
func agentCandidates(goos, home string) []string {
	if goos == "windows" || home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".local", "bin", "agy")}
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
	inst := &contract.Installation{Tool: Tool, Binary: b}
	a.vmu.Lock()
	v := a.version.read(b, func() string { return versionOf(b) })
	a.vmu.Unlock()
	if v != "" {
		inst.Version, inst.SourceVersion = v, "agy --version"
	}
	return inst, nil
}

// LocalSession: a conversation this connector spawned, not ended.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !ConversationRe.MatchString(key) {
		return nil, &contract.No{Reason: "gemini session without readable key"}
	}
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	if c == nil {
		return nil, &contract.No{Reason: "gemini conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.Terminated {
		return nil, &contract.No{Reason: "gemini conversation ended by Odea"}
	}
	s := &contract.LocalSession{Tool: Tool, Key: key, Folder: c.Folder}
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
		"agora/host.session.spawn": {Via: "agy acp in the repository (held via relay outside the service on Linux), declared by the connector " +
			"before its first turn (key: the spawn job)", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "during a turn via agy's PostInvocation hook (injectSteps), while idle or during a background task " +
			"via session/prompt on the held agy acp server (session/resume if restarted)", Reliability: contract.Observed},
		"agora/session.terminate": {Via: "the agy acp server (and its tasks/subagents tree) stopped, no more resumes", Reliability: contract.Observed},
		"agora/session.context.read": {Via: "live usage_update from agy acp (actual context usage)",
			Reliability: contract.Observed},
		"agora/session.model.read": {Via: "the spawn model set via session/set_model on agy acp",
			Reliability: contract.Observed},
		"agora/session.busy.read": {Via: "a session/prompt turn is running on agy acp (non-blocking background tasks)",
			Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a session/prompt, idle between turns; " +
			"no permission wait (bypass)", Reliability: contract.Observed},
		"agora/session.tokens.read": {Via: "usage returned at each agy acp session/prompt, summed over the conversation",
			Reliability: contract.Observed},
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
		return "agy (Antigravity CLI) not found on this machine"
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
		a.Journal("gemini : " + fmt.Sprintf(format, x...))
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
		return "", "", contract.NewRefusal("never run gemini outside a git project: %s is not in any project", folder)
	}
	for _, r := range []string{mainTree, work} {
		if a.samePath(r, a.home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run gemini on %s: the home directory or a root, "+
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
// turn started in `agy acp` with its Odea identity; returns without waiting for
// the end of the turn (`followFirstACPTurn`). Errors: *contract.Refusal,
// *contract.Failure.
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("agy (Antigravity CLI) not found on this machine")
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
	job := fmt.Sprintf("gemini-%d-%d", time.Now().Unix(), a.number)
	a.mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session")
	}
	// The command is checked before declaring anything (the instruction already
	// within the limit).
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.goos)
	model := strings.TrimSpace(l.Model)
	if model == "" {
		model = DefaultModel
	}
	if model != "" && !modelRe.MatchString(model) {
		return nil, contract.NewRefusal("unreadable model %q for agy", model)
	}
	if n, max := promptSize(instruction, "linux"), maxPrompt("linux"); n > max {
		return nil, contract.NewRefusal("prompt of %d bytes exceeds limit of %d: never truncated silently", n, max)
	}
	l.Model = model
	if _, err := ACPCommand(bin, l.Args); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	if err := a.checkGlobalMCP(); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	initialMCP, err := a.prepareACPMCP(root)
	if err != nil {
		return nil, contract.NewRefusal("project MCP in %s: %v", root, err)
	}
	c, d, err := a.declareLaunch(declare, job, root, l)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, agy not started: %v", err)
	}
	// the welcome and the instruction within the limit — the short welcome sheet,
	// then the brief cut with its pointer, if needed (logged).
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SID)
	}
	a.journal("launch %s: held agy acp session started in %s (session %d%s)", job, root, c.SID, launchChoice(model))
	argsCopy := append([]string(nil), l.Args...)
	envCopy := map[string]string{}
	for k, v := range l.Env {
		envCopy[k] = v
	}
	a.inBackground(func() { a.followFirstACPTurn(c, bin, prompt, argsCopy, envCopy, initialMCP) })
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "agy acp", SessionKey: job}, nil
}

// launchChoice: the requested model, for the log.
func launchChoice(model string) string {
	if model != "" {
		return ", model " + model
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
	d, err := declare(contract.Signal{Tool: Tool, Key: job, Cwd: root, Repository: c.Repository, Role: c.Role,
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

// identity: the Odea identity of a turn of the conversation, and its job for
// agy's hooks (`ODEA_GEMINI_JOB`, read by `odea cale gemini`).
func identity(c *conversation) [][2]string {
	out := [][2]string{{"ODEA_SESSION_ID", fmt.Sprint(c.SID)}}
	if c.Code != "" {
		out = append(out, [2]string{"ODEA_SESSION_CODE", c.Code})
	}
	job := c.Job
	if job == "" {
		job = c.Key
	}
	if job != "" {
		out = append(out, [2]string{"ODEA_GEMINI_JOB", job})
	}
	return out
}

// attach: agy's conversation_id of the conversation, persisted.
func (a *Agent) attach(c *conversation, conv, source string) {
	a.mu.Lock()
	already := c.Conversation == conv
	c.Conversation = conv
	a.mu.Unlock()
	if already {
		return
	}
	a.persist()
	a.journal("spawn %s: agy conversation %s attached (%s)", c.Job, conv, source)
}

// conversationOf: agy's conversation_id to resume ("": not known yet).
func (a *Agent) conversationOf(c *conversation) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return c.Conversation
}

// -- end ---------------------------------------------------------------------------------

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
	a.mu.Unlock()
	a.persist()
	if a.closeACPEngineOf(c) {
		return "conversation " + name + ": agy acp server stopped (process tree), will not resume", nil
	}
	return "conversation " + name + ": turn already finished, no process to stop; will not resume", nil
}

// -- delivery ----------------------------------------------------------------------------

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil || c.Terminated {
		return nil, contract.NewRefusal("gemini conversation unknown or ended")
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
	inFlight       map[string]int
	entered        []string
	acks           map[string]bool
	inProgress     bool
	restartPending bool // a wake-up arrived during a delivery turn: it is not lost
	closed         bool
	failures       int
	next           time.Time
}

// markEntered: records `ids` among the entered messages (without duplicates,
// even if the entry is observed first on the stream or by PostInvocation then at
// the end of the turn).
func (l *agentDelivery) markEntered(ids []string) {
	if len(ids) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.addEnteredLocked(ids)
}

// confirmACPEntry: marks `ids` as entered and resets the failure counter as
// soon as the real execution of an ACP prompt is confirmed.
func (l *agentDelivery) confirmACPEntry(ids []string) {
	l.mu.Lock()
	l.failures, l.next = 0, time.Time{}
	l.addEnteredLocked(ids)
	l.mu.Unlock()
}

func (l *agentDelivery) addInFlightLocked(batch []entry) {
	if l.inFlight == nil {
		l.inFlight = map[string]int{}
	}
	for _, e := range batch {
		if e.id != "" {
			l.inFlight[e.id]++
		}
	}
}

func (l *agentDelivery) removeInFlightLocked(batch []entry) {
	if len(l.inFlight) == 0 {
		return
	}
	for _, e := range batch {
		if e.id == "" {
			continue
		}
		if n := l.inFlight[e.id]; n <= 1 {
			delete(l.inFlight, e.id)
		} else {
			l.inFlight[e.id] = n - 1
		}
	}
}

func (l *agentDelivery) releaseInFlight(batch []entry) {
	l.mu.Lock()
	l.removeInFlightLocked(batch)
	l.mu.Unlock()
}

func (l *agentDelivery) addEnteredLocked(ids []string) {
	if l.acks == nil {
		l.acks = map[string]bool{}
	} else if len(l.acks) > 512 {
		l.acks = map[string]bool{}
	}
	for _, id := range ids {
		if id == "" || l.acks[id] {
			continue
		}
		l.acks[id] = true
		l.entered = append(l.entered, id)
	}
}

// takeInTurn: called by `odea cale gemini apres-invocation` during a turn in
// progress — takes off the queue the batch that fits, marks its messages as entered
// at once and returns the text to inject (`""`: nothing waiting).
func (l *agentDelivery) takeInTurn(c *conversation) string {
	a := l.tool
	l.mu.Lock()
	if l.closed || len(l.file) == 0 {
		l.mu.Unlock()
		return ""
	}
	rawBatch, waits, note := batchThatFits(l.file, batchBudget(a.goos), a.goos)
	l.file = waits
	var batch []entry
	var ids []string
	for _, e := range rawBatch {
		if e.id != "" && l.acks[e.id] {
			continue
		}
		batch = append(batch, e)
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	if len(batch) == 0 {
		l.mu.Unlock()
		return ""
	}
	l.failures, l.next = 0, time.Time{}
	l.addEnteredLocked(ids)
	sid := l.sid
	l.mu.Unlock()
	a.noteACPInjection(c)
	if note != "" {
		a.journal("conversation %s : %s", l.key, note)
	}
	a.mu.Lock()
	name := c.Code
	if c.SID > 0 {
		sid = c.SID
	}
	a.mu.Unlock()
	if name == "" {
		name = fmt.Sprint(sid)
	}
	parts := make([]string, 0, 1+len(batch))
	parts = append(parts, batchHeader(name))
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	a.journal("conversation %s: %d message(s) delivered mid-turn (PostInvocation hook)", l.key, len(batch))
	return strings.Join(parts, "\n\n")
}

// isBusy: an active model turn is already running on this conversation (false
// when an ACP session/prompt is only waiting for a background task).
func (a *Agent) isBusy(key string) bool {
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	return a.busyForDelivery(c)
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
		l.markEntered([]string{id})
		l.tool.removeAck(l.key, id)
		return nil
	}
	l.mu.Lock()
	if id != "" && (l.acks[id] || l.inFlight[id] > 0) {
		l.mu.Unlock()
		return nil
	}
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

// failureWait: the initial delay before a new attempt after a failed turn
// (doubled on each consecutive failure up to 10 min).
var failureWait = 30 * time.Second

func (l *agentDelivery) filterUnackedLocked(batch []entry) []entry {
	alreadyQueued := map[string]bool{}
	for _, e := range l.file {
		if e.id != "" {
			alreadyQueued[e.id] = true
		}
	}
	var redeliver []entry
	seen := map[string]bool{}
	for _, e := range batch {
		if e.id != "" {
			if l.acks[e.id] || alreadyQueued[e.id] || seen[e.id] {
				continue
			}
			seen[e.id] = true
		}
		redeliver = append(redeliver, e)
	}
	return redeliver
}

func (l *agentDelivery) requeueLocked(batch []entry) time.Duration {
	if l.closed {
		return 0
	}
	redeliver := l.filterUnackedLocked(batch)
	if len(redeliver) == 0 {
		return 0
	}
	l.file = append(redeliver, l.file...)
	l.failures++
	d := failureWait << min(l.failures-1, 5)
	d = min(d, 10*time.Minute)
	l.next = time.Now().Add(d)
	return d
}

// failInFlightACP: releases the in-flight state of an ACP batch that failed
// asynchronously and, if its messages had not entered yet, puts them back at the
// head of the queue atomically with exponential backoff.
func (l *agentDelivery) failInFlightACP(batch []entry, alreadyEntered bool) {
	l.mu.Lock()
	l.removeInFlightLocked(batch)
	var d time.Duration
	if !alreadyEntered {
		d = l.requeueLocked(batch)
	}
	l.mu.Unlock()
	if d > 0 {
		time.AfterFunc(d, l.push)
	}
}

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
	if l.closed || len(l.file) == 0 || time.Now().Before(l.next) {
		l.mu.Unlock()
		return
	}
	// If a turn is already running (first turn or re-adopted turn), keep the queue
	// intact: the next PostInvocation hook will take it in the middle of the turn, and
	// the end of the turn will restart pousser() as a fallback.
	if l.tool.isBusy(l.key) {
		l.mu.Unlock()
		time.AfterFunc(resumeWait, l.push)
		return
	}
	l.restartPending = false
	batch, waits, note := batchThatFits(l.file, batchBudget(l.tool.goos), l.tool.goos)
	l.file = waits
	l.addInFlightLocked(batch)
	l.inProgress = true
	l.mu.Unlock()
	if note != "" {
		l.tool.journal("conversation %s : %s", l.key, note)
	}
	r := l.turn(batch)
	ok := r != turnFailed && r != turnWaiting
	var failureDelay time.Duration
	l.mu.Lock()
	l.inProgress = false
	if r != turnInFlight {
		l.removeInFlightLocked(batch)
	}
	if r == turnWaiting && !l.closed {
		// The first turn is still running: the batch waits for its end (which restarts
		// delivery), and a new attempt without penalty just in case.
		redeliver := l.filterUnackedLocked(batch)
		if len(redeliver) > 0 {
			l.file = append(redeliver, l.file...)
		}
		time.AfterFunc(resumeWait, l.push)
		if l.restartPending {
			l.restartPending = false
			l.restart()
		}
	} else if !ok && !l.closed {
		failureDelay = l.requeueLocked(batch)
	}
	rest := len(l.file) > 0 && (ok || l.restartPending)
	l.restartPending = false
	l.mu.Unlock()
	if failureDelay > 0 {
		time.AfterFunc(failureDelay, l.push)
	}
	if rest {
		l.restart()
	}
}

// What becomes of a batch.
const (
	turnFailed   = iota // put back in the queue, new attempt later
	turnInFlight        // sent through ACP: the acknowledgement or the requeue follows in the background
	turnAbandon         // the conversation is ended: the batch is dropped, without acknowledgement
	turnWaiting         // a turn of the conversation is already running: put back in the queue, without failure
)

// resumeWait: the new attempt of a batch waiting for the end of a turn.
var resumeWait = 5 * time.Second

// finalRefusal: the failure comes from a guard rail (`contract.Refusal` — never
// gemini outside a git repository…); retrying only helps if the world changes (the
// directory becomes a repository again, provisioning approves again).
func finalRefusal(err error) bool {
	var rf *contract.Refusal
	return errors.As(err, &rf)
}

// noteBlockage: sets the block of a delivery refused by a guard rail; returns
// true on the change of state (the first time only), so that it is said and
// persisted only once while it lasts.
func (a *Agent) noteBlockage(c *conversation, err error) bool {
	a.mu.Lock()
	already := c.BlockedBy != ""
	if !already {
		c.BlockedBy, c.BlockedSince = err.Error(), nowISO()
	}
	a.mu.Unlock()
	if !already {
		a.journal("conversation %s: delivery blocked, session receives nothing further — %v", c.Key, err)
		a.persist()
	}
	return !already
}

// clearBlockage: the guard rail no longer refuses (the directory is a repository
// again…); returns true if a block was lifted, and says so.
func (a *Agent) clearBlockage(c *conversation) bool {
	a.mu.Lock()
	lifted := c.BlockedBy != ""
	if lifted {
		c.BlockedBy, c.BlockedSince = "", ""
	}
	a.mu.Unlock()
	if lifted {
		a.journal("conversation %s: delivery unblocked (guard no longer refuses)", c.Key)
		a.persist()
	}
	return lifted
}

// turn: a resume turn with this batch.
func (l *agentDelivery) turn(batch []entry) int {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return turnAbandon
	}
	folder, role := c.Folder, c.Role
	a.mu.Unlock()
	if a.busyForDelivery(c) {
		return turnWaiting
	}
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.journal("conversation %s: cannot resume, no agy conversation attached", l.key)
		a.TurnFailed(l.key, false, "cannot resume, no agy conversation attached")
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
		a.journal("conversation %s: agy not found, delivery deferred", l.key)
		a.TurnFailed(l.key, false, "agy not found, delivery deferred")
		return turnFailed
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		if finalRefusal(err) {
			// guard rail — said once, not on every attempt.
			a.noteBlockage(c, err)
			a.TurnFailed(l.key, false, err.Error())
			return turnFailed
		}
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	if err := a.approved(mainTree); err != nil {
		if finalRefusal(err) {
			a.noteBlockage(c, err)
			a.TurnFailed(l.key, false, err.Error())
			return turnFailed
		}
		a.journal("conversation %s: resume deferred, %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	a.clearBlockage(c)
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	var ids []string
	for _, e := range batch {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	promptText := strings.Join(parts, "\n\n")
	if _, err := ACPCommand(bin, a.confArgs()); err != nil {
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	return l.acpTurn(c, bin, folder, role, promptText, ids, batch)
}

// CurrentTurn: contract.CurrentTurn — only reports a turn that really holds the
// messages on the machine until it ends (like `claude --resume -p` without a live
// channel). As long as the `PostInvocation` hook is in place in
// `<configFolder>/hooks.json`, messages enter in the middle of a turn as soon as
// the current step ends: announcing after 2 min of a long generation step "will be
// handed over at the end of the turn" was a false positive.
func (l *agentDelivery) CurrentTurn() (string, time.Time, bool) {
	a := l.tool
	if a.hooksInPlace() {
		return "", time.Time{}, false
	}
	a.mu.Lock()
	c := a.convs[l.key]
	sinceStr := ""
	if c != nil {
		sinceStr = c.TurnSince
	}
	a.mu.Unlock()
	if c == nil || !a.busyForDelivery(c) {
		return "", time.Time{}, false
	}
	since, err := time.Parse(time.RFC3339Nano, sinceStr)
	if err != nil {
		since = time.Now().UTC()
	}
	return l.key + ":" + sinceStr, since, true
}

// Blockage: contract.BlockableDelivery.
func (l *agentDelivery) Blockage() string {
	a := l.tool
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.convs[l.key]; c != nil && !c.Terminated {
		return c.BlockedBy
	}
	return ""
}

// Entered: the messages that entered since the last call.
func (l *agentDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.entered
	l.entered = nil
	return out
}

// Pulse: ended by Odea (end decided), or gone from
// `~/.gemini/antigravity-cli/conversations`.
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
		return false, "spawn " + l.key + ": first turn ended without an agy conversation to resume", false
	}
	if _, err := os.Stat(a.convsFolder); err != nil {
		return true, "agy conversations directory unreadable: conversation assumed alive", false
	}
	if machine.IsRegularFile(filepath.Join(a.convsFolder, conv+".db")) {
		if a.acpAlive(c) {
			return true, "conversation held by agy acp server", false
		}
		return true, "conversation resumed by connector (agy acp)", false
	}
	if inTurn || a.acpAlive(c) {
		return true, "session agy acp active", false
	}
	return false, "conversation " + conv + " missing from agy conversations", false
}

func (a *Agent) acpAlive(c *conversation) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	m := c.acp
	a.mu.Unlock()
	return m != nil && m.Alive()
}

func (l *agentDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

func (l *agentDelivery) Detail() string {
	return "by the machine connector: held by agy acp (session/prompt when idle or during a background task, " +
		"PostInvocation hook mid-turn)"
}

var (
	_ contract.CurrentTurn       = (*agentDelivery)(nil)
	_ contract.BlockableDelivery = (*agentDelivery)(nil)
)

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
