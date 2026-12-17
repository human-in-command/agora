package grok

// The Grok Build adapter: spawn, message delivery, termination, and state
// persistence. Each turn runs with the session's Odea identity
// (`ODEA_SESSION_ID`, `ODEA_SESSION_CODE`) and hardened privacy environment.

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

// conversation: a Grok Build conversation spawned by the connector (persisted).
// Key is the Odea session key (the spawn job); SessionUUID is the UUID fixed
// by the connector for `-s`; Conversation is the attached UUID once turn 1
// writes output or finishes (resumed via `--resume`).
type conversation struct {
	Key           string  `json:"key"`
	Job           string  `json:"job"`
	SessionUUID   string  `json:"session_uuid,omitempty"`
	Conversation  string  `json:"conversation,omitempty"`
	Folder        string  `json:"folder"`
	Repository    string  `json:"repository,omitempty"`
	Role          string  `json:"role,omitempty"`
	SID           int64   `json:"session_id,omitempty"`
	Code          string  `json:"code,omitempty"`
	Terminated    bool    `json:"terminated,omitempty"`
	Model         string  `json:"model,omitempty"`
	TurnModel     string  `json:"turn_model,omitempty"`
	TurnSince     string  `json:"turn_since,omitempty"`
	TurnEnd       string  `json:"turn_end,omitempty"`
	Tokens        *tokens `json:"tokens,omitempty"`
	turn          currentTurn
	awaitsFirst   bool
	Persisted     *persistedTurn `json:"persisted_turn,omitempty"`
	ToAcknowledge []string       `json:"to_acknowledge,omitempty"`
}

// Agent: the Grok Build tool adapter.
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
	turnsFolder string
	followStep  time.Duration
	fileState   string
	home        string
	declare     func(sig contract.Signal) (contract.Declared, error)
	sheet       func(sid int64, short bool) (string, error)
	trust       func(folder string) bool
	checked     func(repo string) bool
	genUUID     func() string

	jobs sync.WaitGroup

	mu         sync.Mutex
	convs      map[string]*conversation
	byJob      map[string]*conversation
	number     int
	vmu        sync.Mutex
	version    versionCache
	deliveries deliveries.Deliveries
	onPlan     func(provider, window string, resumed time.Time, detail string)

	readModels    func(bin string) (string, error)
	mmu           sync.Mutex
	modelsRead    []contract.CatalogModel
	binaryModels  string
	modelsModTime time.Time
	modelsStamp   catalogStamp
	modelsTriedAt time.Time

	Journal func(string)
}

// New creates the Grok Build adapter (`conf`: the `outils.grok` section, nil
// for defaults).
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
		turnsFolder: filepath.Join(machine.Expand(state.StateDir()), "grok-tours"),
		followStep:  time.Second,
		fileState:   filepath.Join(machine.Expand(state.StateDir()), "grok.json"),
		home:        machine.PersonalFolder(),
		convs:       map[string]*conversation{},
		byJob:       map[string]*conversation{},
		Journal:     journal,
		readModels:  readCLIModels,
		genUUID:     newSessionUUID,
	}
	a.candidates = func() []string {
		c := agentCandidates(a.goos, a.home)
		if p := machine.FindExecutable("grok"); p != "" {
			c = append(c, p)
		}
		return c
	}
	a.load()
	return a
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
		return contract.NewRefusal("project not approved for grok: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", repo)
	}
	if checked == nil || !checked(repo) {
		return contract.NewRefusal("%s — %s (grok)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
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

// LocalSession: returns a tracked Grok Build conversation spawned by this connector.
func (a *Agent) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !KeyRe.MatchString(key) {
		return nil, &contract.No{Reason: "grok session without readable key"}
	}
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	if c == nil {
		return nil, &contract.No{Reason: "grok conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.Terminated {
		return nil, &contract.No{Reason: "grok conversation ended by Odea"}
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

func (a *Agent) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "grok not found on this machine"
	}
	if err := a.CheckPrivacyConfig(); err != nil {
		return err.Error()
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
		a.Journal("grok : " + fmt.Sprintf(format, x...))
	}
}

// -- persisted state ----------------------------------------------------------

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

// -- spawn --------------------------------------------------------------------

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
		return "", "", contract.NewRefusal("never run grok outside a git project: %s is not in any project", folder)
	}
	for _, r := range []string{mainTree, work} {
		if a.samePath(r, a.home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run grok on %s: the home directory or a root, "+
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

// turnEnv builds the environment for a Grok Build turn, always appending
// `hardenedEnv` last so telemetry, trace uploads, auto-updates and subagents
// remain disabled regardless of host or user env settings.
func (a *Agent) turnEnv(extra map[string]string, role string, sup [][2]string) []string {
	allSup := make([][2]string, 0, len(sup)+len(hardenedEnv))
	allSup = append(allSup, sup...)
	allSup = append(allSup, hardenedEnv...)
	return machine.LaunchEnv(os.Environ(), discardedEnv, extra, role, allSup...)
}

// Launch: contract.Launches.
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("grok not found on this machine")
	}
	mainTree, root, err := a.chosenRepo(l.Folder)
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
	a.mu.Lock()
	declare := a.declare
	a.number++
	job := fmt.Sprintf("grok-%d-%d", time.Now().Unix(), a.number)
	gen := a.genUUID
	a.mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in headless mode)")
	}
	if gen == nil {
		gen = newSessionUUID
	}
	sessionUUID := gen()

	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.goos)
	args := append(a.confArgs(), l.Args...)
	turn := Turn{Invite: instruction, Folder: root, SessionID: sessionUUID, Args: args, Model: model}
	if _, err := GrokCommand(a.goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := a.declareLaunch(declare, job, sessionUUID, root, l, model)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, grok not started: %v", err)
	}
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SID)
	}
	unit := turnUnitName(c)
	promptFile := ""
	if a.launchFile != nil {
		if pf, err := a.writePromptFile(unit, prompt); err == nil {
			promptFile = pf
		}
	}
	turn.Invite = prompt
	turn.PromptFile = promptFile
	argv, err := GrokCommand(a.goos, bin, turn)
	if err != nil {
		if promptFile != "" {
			os.Remove(promptFile)
		}
		a.mu.Lock()
		c.Terminated, c.awaitsFirst = true, false
		a.mu.Unlock()
		a.persist()
		return nil, contract.NewRefusal("%v", err)
	}
	sup := append(identity(c), [2]string{"ODEA_GROK_JOB", job})
	env := l.Env
	if len(env) == 0 {
		env = a.confEnv()
	}
	t, detached, err := a.launchProcess(argv, root, a.turnEnv(env, l.Role, sup), unit)
	if err != nil {
		if promptFile != "" {
			os.Remove(promptFile)
		}
		a.mu.Lock()
		c.Terminated, c.awaitsFirst = true, false
		a.mu.Unlock()
		a.persist()
		return nil, contract.NewFailure("grok failed to start: %v", err)
	}
	a.memorize(c, t, detached, true, promptFile, nil)
	a.journal("spawn %s: turn started in %s (session %d, model %s, uuid %s)", job, root, c.SID, model, sessionUUID)
	a.inBackground(func() { a.followFirstTurn(c, t) })
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "grok -p", SessionKey: job}, nil
}

func (a *Agent) declareLaunch(declare func(contract.Signal) (contract.Declared, error), job, sessionUUID, root string,
	l contract.Launch, model string) (*conversation, contract.Declared, error) {
	c := &conversation{
		Key:         job,
		Job:         job,
		SessionUUID: sessionUUID,
		Folder:      root,
		Repository:  strings.TrimSpace(l.Repository),
		Role:        l.Role,
		Model:       model,
		awaitsFirst: true,
	}
	a.retain(c)
	d, err := declare(contract.Signal{
		Tool:       Tool,
		Key:        job,
		Cwd:        root,
		Repository: c.Repository,
		Role:       c.Role,
		Source:     "startup",
		Action:     l.Action,
	})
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

func identity(c *conversation) [][2]string {
	out := [][2]string{{"ODEA_SESSION_ID", fmt.Sprint(c.SID)}}
	if c.Code != "" {
		out = append(out, [2]string{"ODEA_SESSION_CODE", c.Code})
	}
	return out
}

func (a *Agent) followFirstTurn(c *conversation, t currentTurn) {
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
		a.journal("spawn %s: ended during its first turn (%s)", c.Job, exitCode(errTurn))
		return
	}
	a.renderFirstTurn(c, output, errTurn, errs)
}

func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string) {
	code := exitCode(errTurn)
	if errTurn == errProcessExited {
		code = "readopted"
	}
	r := ParseOutput(output)
	a.noteResult(c, r)
	if err := r.Err(); err != nil {
		a.reportRateLimit(r, errs)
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
	if errTurn != nil && errTurn != errProcessExited {
		a.reportRateLimit(r, errs)
	}
	a.journal("launch %s: first turn completed (%s, conversation %s, %s)",
		c.Job, code, a.conversationOf(c), a.saidReply(c, r.Text))
}

func (a *Agent) attach(c *conversation, conv, source string) {
	if !SessionRe.MatchString(conv) {
		return
	}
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
		a.journal("conversation %s: grok opened another session (%s, was %s), without prior context",
			c.Key, conv, previous)
		return
	}
	a.journal("spawn %s: Grok session %s attached (%s)", c.Job, conv, source)
}

func (a *Agent) conversationOf(c *conversation) string {
	a.mu.Lock()
	conv := c.Conversation
	seed := c.SessionUUID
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
		} else if r.HasEvents && seed != "" {
			a.attach(c, seed, "first turn output header")
			return seed
		}
	}
	return ""
}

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

// -- end ----------------------------------------------------------------------

func done(t currentTurn) bool {
	select {
	case <-t.Finished():
		return true
	default:
		return false
	}
}

// Terminate: contract.Terminates.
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

// -- delivery -----------------------------------------------------------------

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil || c.Terminated {
		return nil, contract.NewRefusal("grok conversation unknown or ended")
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
	thread string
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
	restartPending bool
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

func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

func (l *agentDelivery) restart() { l.tool.inBackground(l.push) }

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
	r := l.turn(batch)
	ok := r != turnFailed && r != turnWaiting
	l.mu.Lock()
	l.inProgress = false
	if r == turnWaiting && !l.closed {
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
	rest := len(l.file) > 0 && ok
	l.mu.Unlock()
	if rest {
		l.restart()
	}
}

const (
	turnFailed = iota
	turnEntered
	turnAbandon
	turnWaiting
)

var resumeWait = 5 * time.Second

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
		a.journal("conversation %s: cannot resume, no Grok session attached", l.key)
		a.TurnFailed(l.key, false, "cannot resume, no Grok session attached")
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
		a.journal("conversation %s: grok not found, delivery deferred", l.key)
		a.TurnFailed(l.key, false, "grok not found, delivery deferred")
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
	if err := a.CheckPrivacyConfig(); err != nil {
		a.journal("conversation %s: resume refused, %v", l.key, err)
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
	prompt := strings.Join(parts, "\n\n")
	unit := turnUnitName(c)
	promptFile := ""
	if a.launchFile != nil {
		if pf, err := a.writePromptFile(unit, prompt); err == nil {
			promptFile = pf
		}
	}
	argv, err := GrokCommand(a.goos, bin, Turn{
		Invite:     prompt,
		PromptFile: promptFile,
		Folder:     folder,
		Resumption: resumed,
		Args:       a.confArgs(),
		Model:      id.Model,
	})
	if err != nil {
		if promptFile != "" {
			os.Remove(promptFile)
		}
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	t, detached, err := a.launchProcess(argv, folder, a.turnEnv(a.confEnv(), role, identity(&id)), unit)
	if err != nil {
		if promptFile != "" {
			os.Remove(promptFile)
		}
		a.journal("conversation %s: resume failed (%v)", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	a.mu.Lock()
	if c.turn != nil || c.Terminated {
		a.mu.Unlock()
		_ = t.Stop()
		abandonFiles(t, promptFile)
		return turnWaiting
	}
	a.mu.Unlock()
	var ids []string
	for _, e := range batch {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	a.memorize(c, t, detached, false, promptFile, ids)
	defer a.eraseTurn(c, t)
	a.journal("conversation %s: resume turn started (session %s)", l.key, resumed)
	output, errTurn := t.Result()
	errs := t.Errors()
	code := exitCode(errTurn)
	a.mu.Lock()
	if c.turn == t {
		c.turn = nil
	}
	finished := c.Terminated
	a.mu.Unlock()
	if finished {
		a.journal("conversation %s: resume turn finished (%s, session %s)", l.key, code, resumed)
		return turnAbandon
	}
	r := ParseOutput(output)
	a.noteResult(c, r)
	if err := r.Err(); err != nil {
		a.reportRateLimit(r, errs)
		err = withErrors(fmt.Errorf("%v (%s)", err, code), errs)
		a.journal("conversation %s: resume turn failed (%s, session %s), %d message(s) requeued: %v",
			l.key, code, resumed, len(batch), contract.JournalCause(err.Error()))
		if contract.ModelGone(err.Error()) {
			// the provider withdrew the model: no retry — the batch is dropped
			// (turnAbandon), the session state says what to do
			a.TurnGaveUp(l.key, false, err.Error())
			return turnAbandon
		}
		if !r.RateLimited() {
			a.TurnFailed(l.key, false, err.Error())
		}
		return turnFailed
	}
	a.journal("conversation %s: resume turn completed (%s, session %s, %s)",
		l.key, code, resumed, a.saidReply(c, r.Text))
	a.TurnSucceeded(l.key)
	return turnEntered
}

func (l *agentDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.entered
	l.entered = nil
	return out
}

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
	return false, "launch " + l.key + ": first turn ended without a Grok session to resume", false
}

func (l *agentDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

func (l *agentDelivery) Detail() string {
	return "by the machine connector: each message batch resumes the conversation (grok --resume)"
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
)
