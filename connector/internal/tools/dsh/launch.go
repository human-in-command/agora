package dsh

// Spawn and termination of a dsh conversation. The first turn runs without
// `--session-id`; the dsh session id is read from the first `session` event
// of the turn's output and recorded on the conversation. The three cases of
// a connector death between the launch and that event (kill-tested on dsh):
// PID alive → the output file is tailed, the id appears in its first line;
// PID dead with the session line present → the id is adopted, the session is
// durable on disk, the next turn resumes it (`--session-id`); PID dead
// without the line → no session directory exists, nothing to resume, the
// turn is given up (the flock is released on death — no orphan).

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

// nodeGuard: refuses the launch when the Node running dsh is too old — dsh
// then stops without a word (`dsh --version` prints nothing, exit 0).
func (a *Agent) nodeGuard(bin string, env []string) error {
	if a.versionOf(bin, env) != "" {
		return nil
	}
	node := ""
	if a.nodeVersion != nil {
		node = a.nodeVersion(env)
	}
	if nodeTooOld(node) || node == "" {
		return contract.NewRefusal("dsh printed no version: the Node running it is too old (%s) — dsh needs Node >= 22 "+
			"and stops silently on older; refusing the launch", orUnknown(node))
	}
	return contract.NewRefusal("dsh --version printed no version under this environment (node %s); refusing the launch", node)
}

func orUnknown(s string) string {
	if s == "" {
		return "node not found on PATH"
	}
	return s
}

// Launch: contract.Launches.
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("dsh not found on this machine")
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
	if model != "" {
		if err := ModelAllowed(model); err != nil {
			return nil, contract.NewRefusal("%v", err)
		}
	}
	if provider == "" && model != "" {
		provider, _, _ = strings.Cut(model, "/")
	}
	if provider != "" && model == "" {
		return nil, contract.NewRefusal("a model is required for dsh on provider %s (provider/model)", provider)
	}
	a.mu.Lock()
	declare := a.declare
	a.number++
	job := fmt.Sprintf("dsh-%d-%d", time.Now().Unix(), a.number)
	a.mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in dsh headless)")
	}
	env0 := l.Env
	if len(env0) == 0 {
		env0 = a.confEnv()
	}
	// The guards judge on the environment the turn will really have (the
	// connector's, plus the machine configuration's `env`, plus the launch's).
	env, err := a.routeEnv(a.turnEnv(env0, l.Role), provider)
	if err != nil {
		return nil, err
	}
	if err := a.nodeGuard(bin, env); err != nil {
		return nil, err
	}
	// dsh uses its own credentials (the route's environment variable in the
	// turn environment): a provider without a key readable by dsh is refused
	// here, no key is ever copied from another tool's configuration.
	if provider != "" && !a.dshReadable(provider, env) {
		return nil, contract.NewRefusal("no credential readable by dsh for provider %s (the route's environment variable in the launch environment, or a custom route in the headless profile): spawn refused", provider)
	}
	patch, err := a.writePatch(job, model)
	if err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	resend := turnspine.ResendBrief(l.Thread, l.BriefMsg)
	instruction, _ := turnspine.FirstPrompt("", nil, l.Instruction, resend, a.goos)
	args := append(a.confArgs(), l.Args...)
	turn := Turn{Invite: instruction, Folder: root, Patch: patch, Args: args}
	if _, err := DshCommand(a.goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := a.declareLaunch(declare, job, root, l, model)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, dsh not started: %v", err)
	}
	prompt, note := turnspine.FirstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SID)
	}
	turn.Invite = prompt
	argv, _ := DshCommand(a.goos, bin, turn)
	finalEnv, rerr := a.routeEnv(a.turnEnv(env0, l.Role, append(identity(c), [2]string{"ODEA_DSH_JOB", job})...), provider)
	if rerr != nil {
		return nil, rerr
	}
	startedAt := time.Now()
	t, detached, err := a.launchProcess(argv, root, finalEnv, turnUnitName(c))
	if err != nil {
		a.mu.Lock()
		c.Terminated, c.awaitsFirst = true, false
		a.mu.Unlock()
		a.persist()
		return nil, contract.NewFailure("dsh failed to start: %v", err)
	}
	a.memorize(c, t, detached, true, nil, startedAt)
	a.journal("spawn %s: turn started in %s (session %d, model %s)", job, root, c.SID, model)
	a.inBackground(func() { a.followFirstTurn(c, t, startedAt) })
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "dsh headless --json", SessionKey: job}, nil
}

func (a *Agent) declareLaunch(declare func(contract.Signal) (contract.Declared, error), job, root string,
	l contract.Launch, model string) (*conversation, contract.Declared, error) {
	c := &conversation{
		Key: job, Job: job, Folder: root, Repository: strings.TrimSpace(l.Repository), Role: l.Role,
		Model: model, awaitsFirst: true, firstDone: make(chan struct{}),
	}
	a.retain(c)
	d, err := declare(contract.Signal{
		Tool: Tool, Key: job, Cwd: root, Repository: c.Repository, Role: c.Role,
		Source: "startup", Action: l.Action,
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

// sessionOnDisk: dsh wrote the session somewhere under DSH_HOME (the session
// log directory, or the plain-JSON projection) — the session resumes.
func (a *Agent) sessionOnDisk(c *conversation, id string) bool {
	if id == "" {
		return false
	}
	if SessionDurable(a.homeDir, c.Folder, id) {
		return true
	}
	if p := projectionFor(a.homeDir, id); p != "" {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// collectResult: parses the turn's event stream, adopts the dsh session id
// from the first `session` event, then reads the projection file for the
// durable totals / context / model (never estimated).
func (a *Agent) collectResult(c *conversation, output, errs string, exitErr error, startedAt time.Time) Result {
	r := ParseEvents(output)
	a.mu.Lock()
	if r.Session != "" && c.SessionID == "" {
		c.SessionID = r.Session
	}
	id := c.SessionID
	if id == "" {
		id = r.Session
	}
	a.mu.Unlock()
	if id != "" {
		if info, ok := a.readProjection(id); ok {
			if info.Model != "" {
				r.Provider = strings.ToLower(strings.SplitN(info.Model, "/", 2)[0])
			}
			a.noteSession(c, info, true)
		}
	}
	// The output decides. A re-adopted turn always carries errProcessExited:
	// that alone is no error — a turn that finished well is done, and a turn
	// cut before its `final` event is not finished (Result.Err), whatever the
	// exit code. A real exit error only counts when no `final` closed the run.
	if !r.sawFinal && exitErr != nil && !errors.Is(exitErr, errProcessExited) {
		r.ErrMessage = withErrors(fmt.Errorf("%s", exitCode(exitErr)), errs).Error()
		r.outcome = "error"
	}
	return r
}

// readProjection: parses the projection file of `id` in the connector's dsh
// home. ok=false when unreadable — a missing reading is declared missing and
// leaves the former values alone.
func (a *Agent) readProjection(id string) (Projection, bool) {
	path := projectionFor(a.homeDir, id)
	if path == "" {
		return Projection{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Projection{}, false
	}
	return ParseProjection(raw), true
}

// noteSession: records the projection's durable readings on the conversation.
// An unreadable projection changes nothing; within a readable one, a reading the
// file does not carry (context 0, empty model) leaves the former value alone.
func (a *Agent) noteSession(c *conversation, info Projection, ok bool) {
	if !ok {
		return
	}
	a.mu.Lock()
	if info.Model != "" {
		c.TurnModel = info.Model
	}
	t := c.Tokens
	if t == nil {
		t = &tokens{}
	}
	t.Input, t.Output = info.Tokens.Input, info.Tokens.Output
	t.CacheRead, t.CacheWrite = info.Tokens.CacheRead, info.Tokens.CacheWrite
	if info.Context > 0 {
		t.Context, t.ContextAt = info.Context, nowISO()
		t.Window = info.Window
	}
	c.Tokens = t
	a.mu.Unlock()
	a.persist()
}

func (a *Agent) followFirstTurn(c *conversation, t currentTurn, startedAt time.Time) {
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
		a.signalFirstDone(c)
		a.mu.Unlock()
		if q, ok := a.deliveries.ByKey(c.Key).(*turnspine.Queue[*conversation]); ok {
			q.Restart()
		}
	}()
	if finished {
		a.journal("spawn %s: ended during its first turn (%s)", c.Job, exitCode(errTurn))
		return
	}
	a.renderFirstTurn(c, output, errTurn, errs, startedAt)
}

// renderFirstTurn: folds the first turn in. The first turn runs without
// `--session-id`; the id of its first `session` event is adopted, and a
// failed first turn is resumable exactly when the session is on disk.
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string, startedAt time.Time) {
	code := exitCode(errTurn)
	if errors.Is(errTurn, errProcessExited) {
		code = "readopted"
	}
	r := a.collectResult(c, output, errs, errTurn, startedAt)
	a.mu.Lock()
	if r.LastTool != "" {
		c.LastTool = r.LastTool
	}
	if r.LastPhase != "" {
		c.LastPhase = r.LastPhase
	}
	id := c.SessionID
	durable := id != "" && a.sessionOnDisk(c, id)
	a.mu.Unlock()
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%w (%s)", err, code), errs)
		if durable {
			// The session id was captured and the session is durable: the
			// next message resumes it (--session-id) — a failed first turn is
			// not lost (a 429 first turn included: the brief is in the log).
			a.journal("spawn %s: first turn failed, session %s resumable: %v", c.Job, id, contract.JournalCause(err.Error()))
			a.TurnFailed(c.Key, true, err.Error())
		} else {
			// No session event, no session on disk: nothing to resume.
			a.journal("spawn %s: first turn failed, no session on disk to resume: %v", c.Job, contract.JournalCause(err.Error()))
			a.TurnGaveUp(c.Key, true, err.Error())
		}
		return
	}
	a.journal("launch %s: first turn completed (%s, session %s, %s)", c.Job, code, id, a.saidReply(c, r.Text))
}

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
