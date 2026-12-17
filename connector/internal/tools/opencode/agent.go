package opencode

// The adapter: spawn, delivery and end of a conversation (see the package
// documentation). Each turn starts with the session's Odea identity
// (ODEA_SESSION_ID, ODEA_SESSION_CODE): `odea` works from the first turn.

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

// conversation: a conversation spawned by the connector (persisted). Key: its
// Odea session key — the spawn job. Conversation: OpenCode's session, once read
// from a turn's output.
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
	// the model, provider, account and reasoning level of the spawn, reused on
	// each turn, and the model of the last finished turn.
	Provider    string `json:"provider,omitempty"`
	AccountKey  string `json:"account_key,omitempty"`
	AccountType string `json:"account_type,omitempty"`
	Model       string `json:"model,omitempty"`
	Variant     string `json:"variant,omitempty"`
	TurnModel   string `json:"turn_model,omitempty"`
	// coldStartMargin: extra startup grace when launching against a cold
	// endpoint (warm == false); zero when already warm or not applicable.
	coldStartMargin time.Duration
	// the start of the turn in progress, the end of the last one, and the
	// cumulated tokens of the finished turns.
	TurnSince string      `json:"turn_since,omitempty"`
	TurnEnd   string      `json:"turn_end,omitempty"`
	Tokens    *tokens     `json:"tokens,omitempty"`
	turn      currentTurn // the turn in progress, if there is one
	// awaitsFirst: declared, its first turn not finished yet. Not persisted.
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
	// the persisted state and the home directory.
	candidates  func() []string
	gitRoot     func(string) string
	workRoot    func(string) string
	start       func(argv []string, folder string, env []string) (currentTurn, error)
	launchFile  func(argv []string, folder string, env []string, output, errs string) (currentTurn, error)
	offService  func(cmd []string, unit string) []string
	turnsFolder string
	followStep  time.Duration
	fileState   string
	home        string
	declare     func(sig contract.Signal) (contract.Declared, error)
	sheet       func(sid int64, short bool) (string, error) // the short welcome sheet (prompt.go)
	trust       func(folder string) bool
	checked     func(repo string) bool // the repository's tick box

	// jobs: the monitoring of turns and the delivery attempts in progress.
	jobs sync.WaitGroup

	mu         sync.Mutex
	convs      map[string]*conversation // by key
	byJob      map[string]*conversation
	number     int
	vmu        sync.Mutex
	version    versionCache
	deliveries deliveries.Deliveries
	// onPlan: reports the account's spent daily quota to the server at once.
	onPlan func(provider, window string, resumed time.Time, detail string)

	// The model catalog (models.go): its reader (replaceable by tests) and its cache.
	readModels       func(bin, provider string) (string, error)
	mmu              sync.Mutex
	modelsRead       []contract.CatalogModel
	modelsByProvider map[string]*providerCatalogCache
	binaryModels     string
	modelsModTime    time.Time
	modelsTriedAt    time.Time
	// accountProvider: the provider of the account this installation draws
	// on, wired by the connector (contract.AccountProvider); "" = not wired,
	// the catalogue then reads the default provider (FreeProvider).
	accountProvider string
	modelsProvider  string

	// Test hooks for deterministic cold-start / transient retry timing.
	sleep func(time.Duration)
	now   func() time.Time

	// Journal: the service log, injected (nil: silent).
	Journal func(string)
}

// New: the OpenCode adapter. `conf`: its section of the machine configuration
// (nil: defaults).
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Agent {
	if conf == nil {
		conf = pyjson.New()
	}
	a := &Agent{machine: m, conf: conf, goos: m.Name(), gitRoot: machine.GitRoot,
		workRoot: machine.WorkRoot, start: startTurn,
		launchFile: startTurnOnFiles, offService: machine.OutsideService,
		turnsFolder: filepath.Join(machine.Expand(state.StateDir()), "opencode-tours"),
		followStep:  time.Second,
		fileState:   filepath.Join(machine.Expand(state.StateDir()), "opencode.json"),
		home:        machine.PersonalFolder(),
		convs:       map[string]*conversation{}, byJob: map[string]*conversation{}, Journal: journal,
		readModels: readCLIModels}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, a.home)
		if p := machine.FindExecutable("opencode"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.load()
	return a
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

// ApprovalJudge: contract.ApprovalJudge — without a judge, no repository is
// considered approved.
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
		return contract.NewRefusal("project not approved for opencode: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", repo)
	}
	if checked == nil || !checked(repo) {
		return contract.NewRefusal("%s — %s (opencode)", contract.RefusalRepositoryNotApproved, repo)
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
		inst.Version, inst.SourceVersion = v, "opencode --version"
	}
	return inst, nil
}

// LocalSession: a conversation this connector spawned, not ended.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !KeyRe.MatchString(key) {
		return nil, &contract.No{Reason: "opencode session without readable key"}
	}
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	if c == nil {
		return nil, &contract.No{Reason: "opencode conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.Terminated {
		return nil, &contract.No{Reason: "opencode conversation ended by Odea"}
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
		"agora/host.session.spawn": {Via: "opencode run --format json --dir <repo> --auto, declared by the connector " +
			"before its first turn (key: the spawn job)", Reliability: contract.Observed},
		"agora/session.wake.push": {Via: "one opencode run --session <ses_…> turn per batch of messages",
			Reliability: contract.Observed},
		"agora/session.terminate":  {Via: "current turn process tree killed, no more resumes", Reliability: contract.Assumed},
		"agora/session.model.read": {Via: "the spawn model, passed on each turn (--model)", Reliability: contract.Observed},
		"agora/session.busy.read": {Via: "the opencode turn started by the connector is still running (tracked process)",
			Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "working during a turn started by the connector, idle between turns; " +
			"permissions approved by --auto", Reliability: contract.Observed},
		"agora/session.tokens.read": {Via: "step_finish tokens of each turn, summed over the conversation",
			Reliability: contract.Observed},
		"agora/session.context.read": {Via: "total tokens of the last step_finish: the fill level of the last model call",
			Reliability: contract.Observed},
	}
}

// WhyNot: contract.WhyNot.
func (*Agent) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "no on-demand compaction in opencode run",
		"agora/host.sessions.list":      "only conversations spawned by the connector are tracked",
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
	if a.deliveries.De(s) != nil {
		return ""
	}
	return "no deliverer: conversation is handed over to the connector at spawn"
}

func (a *Agent) journal(format string, x ...any) {
	if a.Journal != nil {
		a.Journal("opencode : " + fmt.Sprintf(format, x...))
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

func (a *Agent) samePath(x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	if a.goos == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// chosenRepo: the MAIN repository of the requested directory (the one that is
// approved) and the working root where the session runs (the worktree), or the
// refusal — never outside a git repository, never the home directory nor a root.
func (a *Agent) chosenRepo(folder string) (mainTree, work string, err error) {
	if folder != "" {
		mainTree, work = a.gitRoot(folder), a.workRoot(folder)
	}
	if mainTree == "" || work == "" {
		return "", "", contract.NewRefusal("never run opencode outside a git project: %s is not in any project", folder)
	}
	for _, r := range []string{mainTree, work} {
		if a.samePath(r, a.home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run opencode on %s: the home directory or a root, "+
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

// turnEnv: the environment of a turn.
func (a *Agent) turnEnv(extra map[string]string, role string, sup [][2]string) []string {
	return machine.LaunchEnv(os.Environ(), discardedEnv, extra, role, sup...)
}

// Launch: contract.Launches — the session declared under the job, then its first
// turn started with its Odea identity; returns without waiting for the end of
// the turn (followFirstTurn). Errors: *contract.Refusal, *contract.Failure.
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("opencode not found on this machine")
	}
	mainTree, root, err := a.chosenRepo(l.Folder)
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
				provLabel = FreeProvider
			}
			return nil, contract.NewRefusal("no model known for opencode (opencode models %s --verbose "+
				"returned none): spawn refused rather than falling back to an unintended model", provLabel)
		}
	}
	if provider == "" {
		if p, _, ok := strings.Cut(model, "/"); ok {
			provider = p
		}
	}
	a.mu.Lock()
	declare := a.declare
	a.number++
	job := fmt.Sprintf("opencode-%d-%d", time.Now().Unix(), a.number)
	a.mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in opencode run)")
	}
	// The command is checked before declaring anything (the instruction already
	// within the limit).
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.goos)
	args := append(a.confArgs(), l.Args...)
	turn := Turn{Invite: instruction, Folder: root, Args: args, Model: model, Variant: strings.TrimSpace(l.Reasoning)}
	if _, err := OpenCodeCommand(a.goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := a.declareLaunch(declare, job, root, l, provider, model, turn.Variant)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, opencode not started: %v", err)
	}
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SID)
	}
	turn.Invite = prompt
	argv, _ := OpenCodeCommand(a.goos, bin, turn)
	sup := append(identity(c), [2]string{"ODEA_OPENCODE_JOB", job})
	env := l.Env
	if len(env) == 0 {
		env = a.confEnv()
	}
	launchEnv := a.turnEnv(env, l.Role, sup)
	t, detached, err := a.launchProcess(argv, root, launchEnv, turnUnitName(c))
	if err != nil {
		// Declared, never started: ended, its polling will tell the deliverer.
		a.mu.Lock()
		c.Terminated, c.awaitsFirst = true, false
		a.mu.Unlock()
		a.persist()
		return nil, contract.NewFailure("opencode failed to start: %v", err)
	}
	a.memorize(c, t, detached, true, nil)
	if c.coldStartMargin > 0 {
		a.journal("spawn %s: turn started in %s (session %d, model %s, cold-start margin %s)",
			job, root, c.SID, model, c.coldStartMargin)
	} else {
		a.journal("spawn %s: turn started in %s (session %d, model %s)", job, root, c.SID, model)
	}
	spec := firstTurnSpec{argv: argv, folder: root, env: launchEnv}
	a.inBackground(func() { a.followFirstTurn(c, t, spec) })
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "opencode run", SessionKey: job}, nil
}

type firstTurnSpec struct {
	argv   []string
	folder string
	env    []string
}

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

// declareLaunch: the conversation kept under the job (the deliverer looks for it
// as soon as it is declared), then declared; forgotten if the declaration fails.
func (a *Agent) declareLaunch(declare func(contract.Signal) (contract.Declared, error), job, root string,
	l contract.Launch, provider, model, variant string) (*conversation, contract.Declared, error) {
	c := &conversation{
		Key: job, Job: job, Folder: root, Repository: strings.TrimSpace(l.Repository), Role: l.Role,
		Provider: provider, AccountKey: strings.TrimSpace(l.AccountKey), AccountType: strings.TrimSpace(l.AccountType),
		Model: model, Variant: variant, coldStartMargin: l.ColdStartMargin, awaitsFirst: true,
	}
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

// identity: the Odea identity of a turn of the conversation.
func identity(c *conversation) [][2]string {
	out := [][2]string{{"ODEA_SESSION_ID", fmt.Sprint(c.SID)}}
	if c.Code != "" {
		out = append(out, [2]string{"ODEA_SESSION_CODE", c.Code})
	}
	return out
}

// followFirstTurn: the end of the first turn — OpenCode's session attached,
// then delivery restarted for what was waiting. When launching against a cold
// endpoint (coldStartMargin > 0) and receiving a transient 502/503, retries
// with short Retry-After backoff until the cold-start margin is exhausted.
func (a *Agent) followFirstTurn(c *conversation, t currentTurn, spec firstTurnSpec) {
	deadline := a.clock().Add(c.coldStartMargin)
	var spent time.Duration
	attempt := 0
	for {
		output, errTurn := t.Result()
		errs := t.Errors()
		a.mu.Lock()
		if c.turn == t {
			c.turn = nil
		}
		finished := c.Terminated
		a.mu.Unlock()
		a.eraseTurn(c, t)
		if finished {
			a.journal("spawn %s: ended during its first turn (%s)", c.Job, exitCode(errTurn))
			break
		}
		r := ParseOutput(output)
		if r.Err() != nil && r.TransientUnavailable() && c.coldStartMargin > 0 && len(spec.argv) > 0 {
			attempt++
			delay := r.RetryDelay(attempt)
			remaining := deadline.Sub(a.clock())
			if spent+delay <= c.coldStartMargin && remaining > 0 {
				if delay > remaining {
					delay = remaining
				}
				spent += delay
				a.journal("spawn %s: transient HTTP %d during cold start (attempt %d), retrying in %s",
					c.Job, r.ErrStatus, attempt, delay)
				a.wait(delay)
				a.mu.Lock()
				terminated := c.Terminated
				a.mu.Unlock()
				if terminated {
					break
				}
				nextTurn, detached, startErr := a.launchProcess(spec.argv, spec.folder, spec.env, turnUnitName(c))
				if startErr != nil {
					a.journal("spawn %s: cold-start retry failed to start: %v", c.Job, startErr)
					a.TurnGaveUp(c.Key, true, fmt.Sprintf("opencode failed to restart during cold start: %v", startErr))
					break
				}
				a.memorize(c, nextTurn, detached, true, nil)
				t = nextTurn
				continue
			}
		}
		a.renderFirstTurn(c, output, errTurn, errs)
		break
	}
	a.mu.Lock()
	c.awaitsFirst = false
	a.mu.Unlock()
	if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
		l.restart()
	}
}

// renderFirstTurn: the result of a first turn (pipe or re-read file).
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string) {
	code := exitCode(errTurn)
	if errTurn == errProcessExited {
		code = "readopted"
	}
	r := ParseOutput(output)
	a.noteResult(c, r)
	if err := r.Err(); err != nil {
		a.reportRateLimitFor(c, r)
		err = withErrors(fmt.Errorf("%v (%s)", err, code), errs)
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
		return
	}
	a.journal("launch %s: first turn completed (%s, conversation %s, %s)", c.Job, code, r.Session, a.saidReply(c, r.Text))
}

// attach: OpenCode's session of the conversation, persisted.
func (a *Agent) attach(c *conversation, conv, source string) {
	a.mu.Lock()
	already := c.Conversation == conv
	previous := c.Conversation
	c.Conversation = conv
	a.mu.Unlock()
	if already {
		return
	}
	a.persist()
	if previous != "" {
		a.journal("conversation %s: opencode opened another session (%s, was %s), without prior context",
			c.Key, conv, previous)
		return
	}
	a.journal("spawn %s: OpenCode session %s attached (%s)", c.Job, conv, source)
}

// conversationOf: OpenCode's session to resume ("": not known yet) — the
// attached one, otherwise the one the running first turn already wrote at the
// head of its output.
func (a *Agent) conversationOf(c *conversation) string {
	a.mu.Lock()
	conv := c.Conversation
	var out string
	if c.Persisted != nil {
		out = c.Persisted.Output
	}
	a.mu.Unlock()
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
		if KeyRe.MatchString(key) {
			a.retain(&conversation{Key: key, Terminated: true})
			return "conversation " + key + ": no turn in progress, will not resume", nil
		}
		return "", contract.NewRefusal("spawn %s unknown to this connector", pyjson.Str(launched["job"]))
	}
	name := c.Key
	if c.Terminated {
		a.mu.Unlock()
		return "conversation " + name + ": already ended, nothing to stop", nil
	}
	c.Terminated = true
	t := c.turn
	ev := c.Persisted
	a.mu.Unlock()
	a.persist()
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
		return nil, contract.NewRefusal("opencode conversation unknown or ended")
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
// a.jobs.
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
// batch is what fits within the limit; the rest waits at the head of the queue
// for the next turn, and only what went out is acknowledged.
func (l *agentDelivery) push() {
	l.mu.Lock()
	if l.inProgress {
		l.restartPending = true
		l.mu.Unlock()
		return
	}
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
	l.mu.Lock()
	attempt := l.failures + 1
	l.mu.Unlock()
	r, retryDelay := l.turn(batch, attempt)
	ok := r != turnFailed && r != turnWaiting
	l.mu.Lock()
	l.inProgress = false
	if r == turnWaiting && !l.closed {
		// A turn is still running: the batch waits for its end (which restarts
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
		d := retryDelay
		if d <= 0 {
			d = 30 * time.Second << min(l.failures-1, 5)
			d = min(d, 10*time.Minute)
		}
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
func (l *agentDelivery) turn(batch []entry, attempt int) (int, time.Duration) {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return turnAbandon, 0
	}
	if a.turnBusy(c) {
		a.mu.Unlock()
		return turnWaiting, 0
	}
	folder, role := c.Folder, c.Role
	a.mu.Unlock()
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.journal("conversation %s: cannot resume, no OpenCode session attached", l.key)
		a.TurnFailed(l.key, false, "cannot resume, no OpenCode session attached")
		return turnFailed, 0
	}
	a.mu.Lock()
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = l.SessionID()
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: opencode not found, delivery deferred", l.key)
		a.TurnFailed(l.key, false, "opencode not found, delivery deferred")
		return turnFailed, 0
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed, 0
	}
	if err := a.approved(mainTree); err != nil {
		a.journal("conversation %s: resume deferred, %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed, 0
	}
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	argv, err := OpenCodeCommand(a.goos, bin, Turn{Invite: strings.Join(parts, "\n\n"), Folder: folder,
		Resumption: resumed, Args: a.confArgs(), Model: id.Model, Variant: id.Variant})
	if err != nil {
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed, 0
	}
	t, detached, err := a.launchProcess(argv, folder, a.turnEnv(a.confEnv(), role, identity(&id)), turnUnitName(c))
	if err != nil {
		a.journal("conversation %s: resume failed (%v)", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed, 0
	}
	a.mu.Lock()
	if c.turn != nil || c.Terminated {
		// Ended, or another turn started in the meantime: this one stops.
		a.mu.Unlock()
		_ = t.Stop()
		abandonFiles(t)
		return turnWaiting, 0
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
	a.journal("conversation %s: resume turn started (session %s)", l.key, resumed)
	output, errTurn := t.Result()
	code := exitCode(errTurn)
	a.mu.Lock()
	if c.turn == t {
		c.turn = nil
	}
	finished := c.Terminated
	a.mu.Unlock()
	if finished {
		a.journal("conversation %s: resume turn finished (%s, session %s)", l.key, code, resumed)
		return turnAbandon, 0
	}
	r := ParseOutput(output)
	a.noteResult(c, r)
	if err := r.Err(); err != nil {
		a.reportRateLimitFor(c, r)
		err = withErrors(fmt.Errorf("%v (%s)", err, code), t.Errors())
		a.journal("conversation %s: resume turn failed (%s, session %s), %d message(s) requeued: %v",
			l.key, code, resumed, len(batch), contract.JournalCause(err.Error()))
		// Report non-rate-limit failures (including repeated HTTP 502/503) to
		// TurnReporter; turnTroubles absorbs 1–2 transient wake failures before
		// alerting Odea once per series, preventing silent infinite 503 loops.
		if contract.ModelGone(err.Error()) {
			// the provider withdrew the model: no retry — the batch is dropped
			// (turnAbandon: not requeued, not acknowledged; after a restart the
			// unacked ids come back once), the session state says what to do
			a.TurnGaveUp(l.key, false, err.Error())
			return turnAbandon, 0
		}
		if !r.RateLimited() {
			a.TurnFailed(l.key, false, err.Error())
		}
		return turnFailed, retryAfterFailure(r, attempt)
	}
	a.journal("conversation %s: resume turn completed (%s, session %s, %s)", l.key, code, resumed, a.saidReply(c, r.Text))
	a.TurnSucceeded(l.key)
	return turnEntered, 0
}

// Entered: the messages that entered since the last call.
func (l *agentDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.entered
	l.entered = nil
	return out
}

// Pulse: ended by Odea (end decided), or without a session to resume after its
// first turn.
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
	if a.conversationOf(c) != "" {
		return true, "conversation resumed by connector on each message", false
	}
	if inTurn {
		return true, "first turn in progress", false
	}
	return false, "launch " + l.key + ": first turn ended without an OpenCode session to resume", false
}

func (l *agentDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

func (l *agentDelivery) Detail() string {
	return "by the machine connector: each message batch resumes the conversation " +
		"(opencode run --session)"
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

var (
	_ contract.Tool                 = (*Agent)(nil)
	_ contract.Launches             = (*Agent)(nil)
	_ contract.Terminates           = (*Agent)(nil)
	_ contract.Delivers             = (*Agent)(nil)
	_ contract.ReadsContext         = (*Agent)(nil)
	_ contract.ReadsModel           = (*Agent)(nil)
	_ contract.ReadsTurnState       = (*Agent)(nil)
	_ contract.ReadsActivity        = (*Agent)(nil)
	_ contract.ReadsTokens          = (*Agent)(nil)
	_ contract.ReportsExhaustedPlan = (*Agent)(nil)
	_ contract.ModelCatalog         = (*Agent)(nil)
	_ contract.MultiAccountCatalog  = (*Agent)(nil)
	_ contract.ParallelAccounts     = (*Agent)(nil)
)
