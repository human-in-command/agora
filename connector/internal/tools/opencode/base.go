package opencode

// The opencode hooks of the shared base (tools/turnspine) — what differs per
// tool: a new conversation, the facts read from OpenCode's output, resumable
// or not, preparing a turn, and the declared options (watcher, cold-start retry,
// quota window). The core reads them from its own fields.

import (
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

var (
	_ turnspine.Spine[*conversation]      = (*Agent)(nil)
	_ turnspine.Watcher[*conversation]    = (*Agent)(nil)
	_ turnspine.QueueHooks[*conversation] = (*Agent)(nil)
	_ turnspine.Conv                      = (*conversation)(nil)
	_ turnspine.BaseConv                  = (*conversation)(nil)
	_ contract.Delivery                   = (*turnspine.Queue[*conversation])(nil)
)

// SpineFirstPending: no OpenCode session attached yet — a readopted first turn
// must await its result.
func (c *conversation) SpineFirstPending() bool { return c == nil || c.Conversation == "" }

// newConv: a fresh opencode conversation for a spawn job.
func (a *Agent) newConv(job, root string, l contract.Launch, model, thinking string) *conversation {
	c := &conversation{
		Record:          turnspine.NewRecord(job, job, root, strings.TrimSpace(l.Repository), l.Role, model),
		Variant:         thinking,
		coldStartMargin: l.ColdStartMargin,
	}
	c.SetSpineProvider(strings.TrimSpace(l.Provider))
	c.SetSpineAccountKey(strings.TrimSpace(l.AccountKey))
	c.SetSpineAccountType(strings.TrimSpace(l.AccountType))
	c.SetSpineAwaitsFirst(true)
	return c
}

// collectFacts: parses the turn's JSON events, then records the session and
// usage on the conversation — the verdict itself is the base's Classify.
func (a *Agent) collectFacts(c *conversation, output, errs string) turnspine.Facts {
	r := ParseOutput(output)
	a.noteResult(c, r, output)
	f := turnspine.Facts{
		Tool:        Tool,
		Session:     r.Session,
		Stderr:      errs,
		Requests:    int64(r.Steps),
		Text:        r.Text,
		ErrMessage:  r.ErrMessage,
		ErrStatus:   r.ErrStatus,
		RateLimited: r.RateLimited(),
		Transient:   r.TransientUnavailable(),
		Provider:    a.turnProvider(c),
		RetryAfter:  r.RetryAfter,
	}
	if r.Err() != nil {
		f.Outcome = "error"
	} else {
		f.Settled = r.Steps > 0
	}
	// A turn stopped by the silence watcher re-pushes after the hour, not on
	// the default progression: the fact travels with the result.
	if s := strings.ToLower(r.ErrMessage); strings.HasPrefix(s, stoppedByConnector) && (contract.ModelGone(s) || planExhausted(s)) {
		f.RetryAfter = stoppedTurnRetry
	}
	return f
}

// turnProvider: the provider reported for a turn of the conversation — that of
// the spawn, else the model's prefix, else the free default.
func (a *Agent) turnProvider(c *conversation) string {
	if c == nil {
		return FreeProvider
	}
	if p := strings.TrimSpace(c.SpineProvider()); p != "" {
		return p
	}
	if p, _, ok := strings.Cut(strings.TrimSpace(c.Model), "/"); ok && p != "" {
		return p
	}
	return FreeProvider
}

// resumable: an OpenCode session is attached — the next message resumes it.
func (a *Agent) resumable(c *conversation) bool {
	return a.conversationOf(c) != ""
}

// prepareTurn: the opencode pre-flight of a batch turn — the shared checks,
// then one `opencode run --session <ses_…>` process per batch, in the repo,
// with the session identity in its environment.
func (a *Agent) prepareTurn(key string, batch []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
	empty := turnspine.TurnPrep[*conversation]{}
	c, folder, bin, name, ok, outcome := turnspine.PreTurnChecked(&a.Core, key)
	if !ok {
		return empty, outcome, false
	}
	a.Mu.Lock()
	id := *c
	a.Mu.Unlock()
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.SpineJournal("conversation %s: cannot resume, no OpenCode session attached", key)
		a.TurnFailed(key, false, "cannot resume, no OpenCode session attached")
		return empty, turnspine.TurnFailed, false
	}
	parts := []string{turnspine.BatchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.Text)
	}
	modern := a.modernCLI(bin)
	argv, err := OpenCodeCommand(a.Goos, bin, Turn{Invite: strings.Join(parts, "\n\n"), Folder: folder,
		Resumption: resumed, Args: a.confArgs(), Model: id.Model, Variant: id.Variant, Modern: modern})
	if err != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	argv = a.withServer(argv, modern)
	env := turnspine.TurnEnv(&a.Core, a.confEnv(), id.SpineRole(), turnspine.Identity(c)...)
	return turnspine.TurnPrep[*conversation]{Conv: c, Folder: folder, Argv: argv, Env: env}, 0, true
}

// firstRetry: the cold-start retry of the first turn — a transient 502/503
// while the endpoint warms up is retried with the same command, within the
// conversation's cold-start margin.
func (a *Agent) firstRetry(c *conversation, output, _ string, attempt int, startedAt time.Time) time.Duration {
	if c == nil || c.coldStartMargin <= 0 {
		return 0
	}
	r := ParseOutput(output)
	if r.Err() == nil || !r.TransientUnavailable() {
		return 0
	}
	delay := r.RetryDelay(attempt + 1)
	remaining := startedAt.Add(c.coldStartMargin).Sub(a.clock())
	if remaining <= 0 {
		return 0
	}
	if delay > remaining {
		delay = remaining
	}
	return delay
}

// watchTurnHook: the declared watcher of the base — the silence watcher
// lives whole in silence.go.
func (a *Agent) watchTurnHook(c *conversation, ev *persistedTurn) {
	a.openCount(c, ev)
	go a.watchTurn(c, ev)
}

// quotaReportHook: the declared quota window of the base.
func (a *Agent) quotaReportHook(c *conversation, f turnspine.Facts) (string, string, time.Time, string, bool) {
	return quotaReport(c, f.RateLimited, f.ErrMessage, time.Now())
}
