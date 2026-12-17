package dsh

// The dsh hooks of the shared base (tools/turnspine) — what differs per tool:
// a new conversation, the facts read from dsh's output, resumable or not,
// preparing a turn. The core reads them from its own fields.

import (
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

var (
	_ turnspine.Spine[*conversation]      = (*Agent)(nil)
	_ turnspine.QueueHooks[*conversation] = (*Agent)(nil)
	_ turnspine.Conv                      = (*conversation)(nil)
	_ turnspine.BaseConv                  = (*conversation)(nil)
	_ contract.Delivery                   = (*turnspine.Queue[*conversation])(nil)
)

// SpineFirstPending: no dsh session id yet (the first `session` event of the
// readopted first turn has not been read).
func (c *conversation) SpineFirstPending() bool { return c == nil || c.SessionID == "" }

// newConv: a fresh dsh conversation for a spawn job (the first turn runs
// without --session-id; dsh's own id is adopted from its first `session` event).
func (a *Agent) newConv(job, root string, l contract.Launch, model, _ string) *conversation {
	c := &conversation{
		Record: turnspine.NewRecord(job, job, root, strings.TrimSpace(l.Repository), l.Role, model),
	}
	c.SetSpineProvider(strings.TrimSpace(l.Provider))
	return c
}

// collectFacts: parses the turn's event stream, adopts the dsh session id
// from the first `session` event, then reads the projection file for the
// durable totals / context / model (never estimated), and reports what was
// read — the verdict is the base's Classify.
func (a *Agent) collectFacts(c *conversation, output, errs string) turnspine.Facts {
	r := ParseEvents(output)
	a.Mu.Lock()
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
	a.Mu.Unlock()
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

// resumable: the session id was captured and the session is durable on
// disk — the next message resumes it (--session-id).
func (a *Agent) resumable(c *conversation) bool {
	return c.SessionID != "" && a.sessionOnDisk(c, c.SessionID)
}

// prepareTurn: the dsh pre-flight of a batch turn — the shared checks, then
// the route / Node / patch guards, and one `dsh headless --json
// [--session-id <id>]` process per batch, launched with the very
// environment the guards checked.
func (a *Agent) prepareTurn(key string, batch []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
	empty := turnspine.TurnPrep[*conversation]{}
	c, ok, outcome := turnspine.PreTurn(&a.Core, key)
	if !ok {
		return empty, outcome, false
	}
	a.Mu.Lock()
	if c.SessionID == "" {
		// The first turn never reached its first `session` event: it was given
		// up, nothing is on disk. A fresh session is NEVER started without the
		// brief — the batch is abandoned, not run.
		a.Mu.Unlock()
		a.SpineJournal("conversation %s: no dsh session id (the first turn gave up), batch abandoned", key)
		return empty, turnspine.TurnAbandon, false
	}
	a.Mu.Unlock()
	folder, bin, name, ok, outcome := turnspine.Checked(&a.Core, key, c)
	if !ok {
		return empty, outcome, false
	}
	a.Mu.Lock()
	account := a.AccountProvider
	id := *c
	a.Mu.Unlock()
	// The Odea provider of this conversation: the one chosen at spawn, kept on
	// the record so a connector restart remembers it (fallback: the wired
	// account's). On a local subscription the model's prefix is the endpoint's
	// id, not a provider name: the provider stays "local" whatever the
	// prefix — the rule lives once in turnspine.
	provider := id.SpineProvider()
	if provider == "" {
		provider = account
	}
	provider = turnspine.OdeaProvider(provider, id.Model)
	guardEnv, rerr := a.routeEnv(a.turnEnv(turnspine.ConfEnv(&a.Core), id.Role, turnspine.Identity(&id)...), provider)
	if rerr != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, rerr), false
	}
	if err := a.nodeGuard(bin, guardEnv); err != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	patch, err := a.writePatch(id.Key, provider, id.Model)
	if err != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	parts := []string{turnspine.BatchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.Text)
	}
	argv, err := DshCommand(a.Goos, bin, Turn{
		Invite:    strings.Join(parts, "\n\n"),
		Folder:    folder,
		SessionID: id.SessionID, // always set here: a delivered turn resumes the session
		Patch:     patch,
		Args:      turnspine.ConfArgs(&a.Core),
	})
	if err != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	return turnspine.TurnPrep[*conversation]{Conv: c, Folder: folder, Argv: argv, Env: guardEnv}, 0, true
}

// renderFirstTurn: folds the first turn in — the shared base, under the dsh name.
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string, startedAt time.Time) {
	turnspine.RenderFirstTurn(&a.Core, c, output, errTurn, errs, startedAt)
}
