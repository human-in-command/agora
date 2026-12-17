package pi

// Spawn and termination of a Pi conversation — the pi-only prelude (model
// and credential checks, the prompt, the CLI); the declare, the launch of
// the first turn, its follow and fold, and the termination run in the shared
// base (tools/turnspine/base.go), which this file calls under the pi names.

import (
	"fmt"
	"os"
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
	c, d, err := turnspine.DeclareLaunch(a, job, root, l, model, thinking)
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
	if _, err := turnspine.LaunchTurn(a, c, argv, root, a.turnEnv(env, l.Role, sup...)); err != nil {
		return nil, err
	}
	a.journal("spawn %s: turn started in %s (session %d, model %s)", job, root, c.SID, model)
	return &contract.LaunchedSession{Job: job, Name: l.Name, Via: "pi --mode json", SessionKey: job}, nil
}

// identity: the Odea session identity the turn's process carries.
func identity(c *conversation) [][2]string { return turnspine.Identity(c) }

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

// renderFirstTurn: folds the first turn in (live or readopted from disk) —
// in the shared base, under the pi name.
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string, startedAt time.Time) {
	turnspine.RenderFirstTurn(a, c, output, errTurn, errs, startedAt)
}

// Terminate: contract.Terminates — the shared base, under the pi name.
func (a *Agent) Terminate(launched map[string]any) (string, error) {
	return turnspine.Terminate(a, launched)
}
