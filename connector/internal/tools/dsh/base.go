package dsh

// The dsh side of the shared agent base (tools/turnspine/base.go): the Agent
// and the conversation implement the base's hooks, and everything they share
// runs there once. What stays here is dsh-only: the fields its conversation
// carries, the projection file it reads for the durable readings, the route /
// patch / node guards, the CLI it builds, and the env it must not leak.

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

// NewConv: a fresh dsh conversation for a spawn job (the first turn runs
// without --session-id; dsh's own id is adopted from its first `session` event).
func (a *Agent) NewConv(job, root string, l contract.Launch, model, _ string) *conversation {
	return &conversation{
		Key: job, Job: job, Folder: root, Repository: strings.TrimSpace(l.Repository), Role: l.Role,
		Model: model, awaitsFirst: true, firstDone: make(chan struct{}),
	}
}

// NewEnded: a terminated placeholder for an unknown key.
func (a *Agent) NewEnded(key string) *conversation {
	return &conversation{Key: key, Terminated: true}
}

func (a *Agent) BaseTurnFailed(key string, first bool, cause string) { a.TurnFailed(key, first, cause) }
func (a *Agent) BaseTurnGaveUp(key string, first bool, cause string) { a.TurnGaveUp(key, first, cause) }
func (a *Agent) BaseTurnSucceeded(key string)                        { a.TurnSucceeded(key) }

// CollectFacts: parses the turn's event stream, adopts the dsh session id
// from the first `session` event, then reads the projection file for the
// durable totals / context / model (never estimated), and reports what was
// read — the verdict is the base's Classify.
func (a *Agent) CollectFacts(c *conversation, output, errs string) turnspine.Facts {
	r := ParseEvents(output)
	a.mu.Lock()
	if r.Session != "" && c.SessionID == "" {
		c.SessionID = r.Session
	}
	if r.LastPhase != "" {
		c.LastPhase = r.LastPhase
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
	requests := int64(0)
	if r.Text != "" {
		requests = 1
	}
	return turnspine.Facts{
		Tool: Tool, Session: id, Settled: r.sawFinal, Outcome: r.outcome,
		ErrMessage: r.ErrMessage, ErrStatus: r.ErrStatus, Stderr: errs,
		Requests: requests, Text: r.Text, LastTool: r.LastTool,
		Provider: r.Provider, RateLimited: r.RateLimited(),
	}
}

// Resumable: the session id was captured and the session is durable on
// disk — the next message resumes it (--session-id).
func (a *Agent) Resumable(c *conversation) bool {
	return c.SessionID != "" && a.sessionOnDisk(c, c.SessionID)
}

// Reply: what the log says of the turn's reply.
func (a *Agent) Reply(c *conversation, f turnspine.Facts) string {
	return a.saidReply(c, f.Text)
}

// PrepareTurn: the dsh pre-flight of a batch turn — one
// `dsh headless --json [--session-id <id>]` process per batch, launched with
// the very environment the guards checked.
func (a *Agent) PrepareTurn(key string, batch []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
	empty := turnspine.TurnPrep[*conversation]{}
	c, ok, outcome := turnspine.PreTurn(a, key)
	if !ok {
		return empty, outcome, false
	}
	a.mu.Lock()
	if c.SessionID == "" {
		// The first turn never reached its first `session` event: it was given
		// up, nothing is on disk. A fresh session is NEVER started without the
		// brief — the batch is abandoned, not run.
		a.mu.Unlock()
		a.journal("conversation %s: no dsh session id (the first turn gave up), batch abandoned", key)
		return empty, turnspine.TurnAbandon, false
	}
	folder, role := c.Folder, c.Role
	provider := a.accountProvider
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = turnspine.DeliveriesSID(a, key)
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: dsh not found, delivery deferred", key)
		a.TurnFailed(key, false, "dsh not found, delivery deferred")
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
	if id.Model != "" {
		if p, _, ok := strings.Cut(id.Model, "/"); ok {
			provider = p
		}
	}
	guardEnv, rerr := a.routeEnv(a.turnEnv(a.confEnv(), role, identity(&id)...), provider)
	if rerr != nil {
		return empty, turnspine.TurnRefused(a, key, rerr), false
	}
	if err := a.nodeGuard(bin, guardEnv); err != nil {
		return empty, turnspine.TurnRefused(a, key, err), false
	}
	patch, err := a.writePatch(id.Key, id.Model)
	if err != nil {
		return empty, turnspine.TurnRefused(a, key, err), false
	}
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{turnspine.BatchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.Text)
	}
	argv, err := DshCommand(a.goos, bin, Turn{
		Invite:    strings.Join(parts, "\n\n"),
		Folder:    folder,
		SessionID: id.SessionID, // always set here: a delivered turn resumes the session
		Patch:     patch,
		Args:      a.confArgs(),
	})
	if err != nil {
		return empty, turnspine.TurnRefused(a, key, err), false
	}
	return turnspine.TurnPrep[*conversation]{Conv: c, Folder: folder, Argv: argv, Env: guardEnv}, 0, true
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
