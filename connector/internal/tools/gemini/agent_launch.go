package gemini

import (
	"fmt"
	"os"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// -- spawn -------------------------------------------------------------------------------

// chosenRepo: the project of the requested directory (the one that is approved
// and names the session) and the working root where the session runs (the
// worktree, never moved up to the main repository), or the refusal — one rule
// for every tool (machine.ResolveProject).
func (a *Agent) chosenRepo(folder string) (mainTree, work string, err error) {
	a.mu.Lock()
	checked := a.checked
	a.mu.Unlock()
	p, err := machine.ResolveProject(folder, machine.ProjectRules{Home: a.home, Goos: a.goos,
		GitRoot: a.gitRoot, WorkRoot: a.workRoot, Real: machine.RealPath, Approved: checked})
	if err != nil {
		return "", "", err
	}
	return p.Root, p.Work, nil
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
