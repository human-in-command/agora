package pi

// Spawn and termination of a Pi conversation — the pi-only prelude (model and
// credential checks, the prompt, the CLI); the declare, launch, follow, fold
// and termination run in the shared base (tools/turnspine).

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// Launch: contract.Launches.
func (a *Agent) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	bin := a.binary(l.Binary)
	if bin == "" {
		return nil, contract.NewRefusal("pi not found on this machine")
	}
	mainTree, root, err := turnspine.ChosenRepo(&a.Core, l.Folder)
	if err != nil {
		return nil, err
	}
	if err := turnspine.Approved(&a.Core, mainTree); err != nil {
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
	if provider := strings.TrimSpace(l.Provider); provider != "" && model != "" && !turnspine.ServesModel(provider, model) {
		return nil, contract.NewRefusal("model %q is not served by provider %s", model, provider)
	}
	// Pi uses its own credentials (auth.json, models.json, provider env var):
	// a provider without a key readable by Pi is refused here, no key is ever
	// copied from another tool's configuration. On a local subscription the
	// model's prefix is the endpoint's id: the credential is checked on it.
	if model != "" {
		if p := turnspine.ModelPrefix(model); p != "" && !a.piReadable(p) {
			return nil, contract.NewRefusal("no credential readable by Pi for provider %s (auth.json, models.json or its environment variable): spawn refused", p)
		}
	}
	thinking := strings.ToLower(strings.TrimSpace(l.Reasoning))
	if thinking != "" && !thinkingLevels[thinking] {
		a.SpineJournal("launch: reasoning level %q unknown to pi, left to its default", thinking)
		thinking = ""
	}
	a.Mu.Lock()
	declare := a.Declare
	a.Number++
	job := fmt.Sprintf("pi-%d-%d", time.Now().Unix(), a.Number)
	a.Mu.Unlock()
	if declare == nil {
		return nil, contract.NewRefusal("connector cannot declare this session (no hook fires in pi --mode json)")
	}
	resend := resendBrief(l.Thread, l.BriefMsg)
	instruction, _ := firstPrompt("", nil, l.Instruction, resend, a.Goos)
	args := append(turnspine.ConfArgs(&a.Core), l.Args...)
	turn := Turn{
		Invite:     instruction,
		Folder:     root,
		SessionID:  job,
		SessionDir: a.sessionsDir,
		Args:       args,
		Model:      model,
		Thinking:   thinking,
	}
	if _, err := PiCommand(a.Goos, bin, turn); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	c, d, err := turnspine.DeclareLaunch(&a.Core, job, root, l, model, thinking)
	if err != nil {
		return nil, contract.NewFailure("session not declared to Odea, pi not started: %v", err)
	}
	prompt, note := firstPrompt(d.Welcome, func() string { return a.shortSheet(c.SID) }, l.Instruction, resend, a.Goos)
	if note != "" {
		a.SpineJournal("launch %s: %s (session %d)", job, note, c.SID)
	}
	turn.Invite = prompt
	argv, promptFile, _ := a.turnArgvAndPrompt(a.Goos, bin, turn, job)
	sup := append(turnspine.Identity(c), [2]string{"ODEA_PI_JOB", job})
	env := l.Env
	if len(env) == 0 {
		env = turnspine.ConfEnv(&a.Core)
	}
	if _, err := turnspine.LaunchTurn(&a.Core, c, argv, root, turnspine.TurnEnv(&a.Core, env, l.Role, sup...), promptFile); err != nil {
		return nil, err
	}
	a.acknowledgeBrief(job, l.BriefMsg)
	a.SpineJournal("spawn %s: turn started in %s (session %d, model %s)", job, root, c.SID, model)
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: a.launchVia(), SessionKey: job}, nil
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
	a.Mu.Lock()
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
	a.Mu.Unlock()
	a.Persist()
}

// Terminate: contract.Terminates — the shared base, under the pi name.
func (a *Agent) Terminate(launched map[string]any) (string, error) {
	return turnspine.Terminate(&a.Core, launched)
}

// launchVia: how the first turn runs, for the spawn's report.
func (a *Agent) launchVia() string {
	if a.relaysTurns() {
		return "pi --mode rpc (detached relay)"
	}
	return "pi --mode json"
}

// acknowledgeBrief: the brief the launch prompt carries in full is delivered by that
// very prompt — its message is marked delivered, so the queue never hands it to the
// turn again (a steer would repeat it). The messages deposited after the prompt was
// written (the "joined" line) are not in it and stay queued.
func (a *Agent) acknowledgeBrief(job string, brief int64) {
	if brief <= 0 {
		return
	}
	turnspine.Acknowledge(&a.Core, job, []string{strconv.FormatInt(brief, 10)})
}
