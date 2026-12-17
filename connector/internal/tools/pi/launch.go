package pi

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

func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("pi not found on this machine")
	}
	mainTree, root, err := a.chosenRepo(l.Folder)
	if err != nil {
		return nil, err
	}
	if err := a.approved(mainTree); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(l.Model)
	if model != "" {
		if err := ModelAllowed(model); err != nil {
			return nil, contract.NewRefusal("%v", err)
		}
	}
	if provider := strings.TrimSpace(l.Provider); provider != "" && model == "" {
		return nil, contract.NewRefusal("a model is required for pi on provider %s (provider/model)", provider)
	}
	if provider := strings.TrimSpace(l.Provider); provider != "" && model != "" && !strings.HasPrefix(model, provider+"/") {
		return nil, contract.NewRefusal("model %q is not served by provider %s", model, provider)
	}
	// Pi uses its own credentials (auth.json, models.json, provider env var):
	// a provider without a key readable by Pi is refused here, no key is ever
	// copied from another tool's configuration.
	if model != "" {
		if p, _, ok := strings.Cut(model, "/"); ok && !a.piReadable(p) {
			return nil, contract.NewRefusal("no credential readable by Pi for provider %s (auth.json, models.json or its environment variable): spawn refused", p)
		}
	}
	thinking := strings.ToLower(strings.TrimSpace(l.Reasoning))
	if thinking != "" && !thinkingLevels[thinking] {
		a.journal("launch: reasoning level %q unknown to pi, left to its default", thinking)
		thinking = ""
	}
	a.mu.Lock()
	declare := a.declare
	a.number++
	job := fmt.Sprintf("pi-%d-%d", time.Now().Unix(), a.number)
	a.mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in pi --mode json)")
	}
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.goos)
	args := append(a.confArgs(), l.Args...)
	turn := Turn{
		Invite:     instruction,
		Folder:     root,
		SessionID:  job,
		SessionDir: a.sessionsDir,
		Args:       args,
		Model:      model,
		Thinking:   thinking,
	}
	if _, err := PiCommand(a.goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := a.declareLaunch(declare, job, root, l, model, thinking)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, pi not started: %v", err)
	}
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.goos)
	if note != "" {
		a.journal("launch %s: %s (session %d)", job, note, c.SID)
	}
	turn.Invite = prompt
	argv, _ := PiCommand(a.goos, bin, turn)
	sup := append(identity(c), [2]string{"ODEA_PI_JOB", job})
	env := l.Env
	if len(env) == 0 {
		env = a.confEnv()
	}
	startedAt := time.Now()
	t, detached, err := a.launchProcess(argv, root, a.turnEnv(env, l.Role, sup...), turnUnitName(c))
	if err != nil {
		a.mu.Lock()
		c.Terminated, c.awaitsFirst = true, false
		a.mu.Unlock()
		a.persist()
		return nil, contract.NewFailure("pi failed to start: %v", err)
	}
	a.memorize(c, t, detached, true, nil, startedAt)
	a.journal("spawn %s: turn started in %s (session %d, model %s)", job, root, c.SID, model)
	a.inBackground(func() { a.followFirstTurn(c, t, startedAt) })
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "pi --mode json", SessionKey: job}, nil
}

func (a *Agent) declareLaunch(declare func(contract.Signal) (contract.Declared, error), job, root string,
	l contract.Launch, model, thinking string) (*conversation, contract.Declared, error) {
	c := &conversation{
		Key: job, Job: job, Folder: root, Repository: strings.TrimSpace(l.Repository), Role: l.Role,
		Model: model, Thinking: thinking, awaitsFirst: true, firstDone: make(chan struct{}),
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

// collectResult: parses the turn's event stream, then reads the session file
// for the durable totals / context / model (never estimated).
func (a *Agent) collectResult(c *conversation, output, errs string, exitErr error, startedAt time.Time) Result {
	r := ParseEvents(output)
	if r.Session == "" {
		r.Session = c.Key
	}
	if info := a.readSessionFile(c.Key); info.ID != "" {
		if r.Model == "" {
			r.Model = info.Model
			r.Provider = info.Provider
		}
		if r.Thinking == "" {
			r.Thinking = info.Thinking
		}
		a.noteSession(c, info)
	}
	// A re-adopted turn always carries errProcessExited: that alone is no
	// error — the output decides (like Vibe, MergeResults). And the reverse
	// holds: an output cut before Pi's last event (agent_settled) is not a
	// finished turn — its messages are kept (not acknowledged, requeued).
	switch {
	case r.outcome == "" && exitErr != nil && !errors.Is(exitErr, errProcessExited):
		r.ErrMessage = withErrors(fmt.Errorf("%s", exitCode(exitErr)), errs).Error()
		r.outcome = "error"
	case !r.Settled && r.outcome != "error" && r.outcome != "aborted":
		r.ErrMessage = "pi: turn not finished (output cut before agent_settled)"
		r.ErrStatus = 0
		r.outcome = "error"
	}
	return r
}

// readSessionFile: parses the session file of `key` in the connector's
// session store.
func (a *Agent) readSessionFile(key string) SessionInfo {
	path := sessionFileFor(a.sessionsDir, key)
	if path == "" {
		return SessionInfo{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return SessionInfo{}
	}
	return ParseSessionFile(raw)
}

// noteSession: records the session file's durable readings on the conversation.
func (a *Agent) noteSession(c *conversation, info SessionInfo) {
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
	t.Requests = info.Requests
	if info.Context > 0 {
		t.Context, t.ContextAt = info.Context, nowISO()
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
	a.mu.Unlock()
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%w (%s)", err, code), errs)
		// The session id is ours: once Pi wrote the session file, the next
		// message resumes it — a failed first turn is not lost (a 429 first
		// turn included: the brief is in the session file).
		if sessionFileFor(a.sessionsDir, c.Key) != "" {
			a.journal("spawn %s: first turn failed, session resumable: %v", c.Job, contract.JournalCause(err.Error()))
			a.TurnFailed(c.Key, true, err.Error())
		} else {
			a.journal("spawn %s: first turn failed, no session file to resume: %v", c.Job, contract.JournalCause(err.Error()))
			a.TurnGaveUp(c.Key, true, err.Error())
		}
		return
	}
	a.journal("launch %s: first turn completed (%s, session %s, %s)", c.Job, code, r.Session, a.saidReply(c, r.Text))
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
