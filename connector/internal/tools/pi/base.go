package pi

// The pi side of the shared agent base (tools/turnspine/base.go): the Agent
// and the conversation implement the base's hooks, and everything they
// share runs there once. What stays here is pi-only: the fields its
// conversation carries, the session file it reads for the durable readings,
// the CLI it builds, and the env it must not leak.

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

var _ turnspine.Base[*conversation] = (*Agent)(nil)

// -- the base hooks -------------------------------------------------------------------------

func (a *Agent) BaseTool() string                  { return Tool }
func (a *Agent) BaseKeyRe() *regexp.Regexp         { return KeyRe }
func (a *Agent) BaseConf() *pyjson.Object          { return a.conf }
func (a *Agent) BaseHome() string                  { return a.home }
func (a *Agent) BaseFileState() string             { return a.fileState }
func (a *Agent) BaseCandidates() func() []string   { return a.candidates }
func (a *Agent) BaseGitRoot() func(string) string  { return a.gitRoot }
func (a *Agent) BaseWorkRoot() func(string) string { return a.workRoot }

// The getter hooks lock the adapter themselves — call them WITHOUT the lock.

func (a *Agent) BaseDeclare() func(contract.Signal) (contract.Declared, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.declare
}

func (a *Agent) BaseTrust() func(string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trust
}

func (a *Agent) BaseChecked() func(string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.checked
}

func (a *Agent) BaseAccountProvider() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.accountProvider
}

func (a *Agent) BaseOnPlan() func(provider, window string, resumed time.Time, detail string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.onPlan
}

// BaseConvs / BaseByJob: call with the lock held.
func (a *Agent) BaseConvs() map[string]*conversation { return a.convs }
func (a *Agent) BaseByJob() map[string]*conversation { return a.byJob }

// NewConv: a fresh pi conversation for a spawn job (the job is also the Pi
// `--session-id`, so a later turn resumes the same session file).
func (a *Agent) NewConv(job, root string, l contract.Launch, model, thinking string) *conversation {
	return &conversation{
		Key: job, Job: job, Folder: root, Repository: strings.TrimSpace(l.Repository), Role: l.Role,
		Model: model, Thinking: thinking, awaitsFirst: true, firstDone: make(chan struct{}),
	}
}

// NewEnded: a terminated placeholder for an unknown key.
func (a *Agent) NewEnded(key string) *conversation {
	return &conversation{Key: key, Terminated: true}
}

func (a *Agent) BaseTurnFailed(key string, first bool, cause string) { a.TurnFailed(key, first, cause) }
func (a *Agent) BaseTurnGaveUp(key string, first bool, cause string) { a.TurnGaveUp(key, first, cause) }
func (a *Agent) BaseTurnSucceeded(key string)                        { a.TurnSucceeded(key) }

// CollectFacts: parses the turn's event stream, then reads the session file
// for the durable totals / context / model (never estimated), and reports
// what was read — the verdict is the base's Classify.
func (a *Agent) CollectFacts(c *conversation, output, errs string) turnspine.Facts {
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
	return turnspine.Facts{
		Tool: Tool, Session: r.Session, Settled: r.Settled, Aborted: r.Aborted,
		Outcome: r.outcome, ErrMessage: r.ErrMessage, ErrStatus: r.ErrStatus,
		Stderr: errs, Requests: r.Requests, Text: r.Text, LastTool: r.LastTool,
		Provider: r.Provider, RateLimited: r.RateLimited(),
	}
}

// Resumable: the session id is ours — once Pi wrote the session file, the
// next message resumes it (a 429 first turn included: the brief is in the
// session file).
func (a *Agent) Resumable(c *conversation) bool {
	return sessionFileFor(a.sessionsDir, c.Key) != ""
}

// Reply: what the log says of the turn's reply.
func (a *Agent) Reply(c *conversation, f turnspine.Facts) string {
	return a.saidReply(c, f.Text)
}

// PrepareTurn: the pi pre-flight of a batch turn — one
// `pi --mode json --session-id <job>` process per batch, in the repo, with
// the session identity in its environment.
func (a *Agent) PrepareTurn(key string, batch []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
	empty := turnspine.TurnPrep[*conversation]{}
	c, ok, outcome := turnspine.PreTurn(a, key)
	if !ok {
		return empty, outcome, false
	}
	a.mu.Lock()
	folder, role := c.Folder, c.Role
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = turnspine.DeliveriesSID(a, key)
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: pi not found, delivery deferred", key)
		a.TurnFailed(key, false, "pi not found, delivery deferred")
		return empty, turnspine.TurnFailed, false
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		return empty, turnspine.TurnRefused(a, key, err), false
	}
	if err := a.approved(mainTree); err != nil {
		a.journal("conversation %s: turn deferred, %v", key, err)
		a.TurnFailed(key, false, err.Error())
		return empty, turnspine.TurnFailed, false
	}
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.Text)
	}
	argv, err := PiCommand(a.goos, bin, Turn{
		Invite:     strings.Join(parts, "\n\n"),
		Folder:     folder,
		SessionID:  id.Key,
		SessionDir: a.sessionsDir,
		Args:       a.confArgs(),
		Model:      id.Model,
		Thinking:   id.Thinking,
	})
	if err != nil {
		return empty, turnspine.TurnRefused(a, key, err), false
	}
	env := a.turnEnv(a.confEnv(), role, identity(&id)...)
	return turnspine.TurnPrep[*conversation]{Conv: c, Folder: folder, Argv: argv, Env: env}, 0, true
}

// -- the conversation, as the base sees it (nil-safe) ---------------------------------------

func (c *conversation) SpineJob() string {
	if c == nil {
		return ""
	}
	return c.Job
}

func (c *conversation) SpineFolder() string {
	if c == nil {
		return ""
	}
	return c.Folder
}

func (c *conversation) SpineRepository() string {
	if c == nil {
		return ""
	}
	return c.Repository
}

func (c *conversation) SpineRole() string {
	if c == nil {
		return ""
	}
	return c.Role
}

func (c *conversation) SpineSID() int64 {
	if c == nil {
		return 0
	}
	return c.SID
}

func (c *conversation) SetSpineSID(v int64) {
	if c == nil {
		return
	}
	c.SID = v
}

func (c *conversation) SpineCode() string {
	if c == nil {
		return ""
	}
	return c.Code
}

func (c *conversation) SetSpineCode(v string) {
	if c == nil {
		return
	}
	c.Code = v
}

func (c *conversation) SpineLastTool() string {
	if c == nil {
		return ""
	}
	return c.LastTool
}

func (c *conversation) SetSpineLastTool(v string) {
	if c == nil {
		return
	}
	c.LastTool = v
}

func (c *conversation) SetSpineTerminated(v bool) {
	if c == nil {
		return
	}
	c.Terminated = v
}
