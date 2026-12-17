package grok

// The grok hooks of the shared base (tools/turnspine) — what differs per
// tool: a new conversation, the facts read from Grok Build's streaming-json
// output, resumable or not, preparing a turn, and the declared quota window.
// The core reads them from its own fields.

import (
	"os"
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

// SpineFirstPending: no Grok session attached yet — a readopted first turn
// must await its result.
func (c *conversation) SpineFirstPending() bool {
	return c == nil || c.Conversation == ""
}

// newConv: a fresh Grok Build conversation for a spawn job — the UUID fixed by
// the connector for `-s <uuid>` is generated here, once per spawn.
func (a *Agent) newConv(job, root string, l contract.Launch, model, thinking string) *conversation {
	gen := a.genUUID
	if gen == nil {
		gen = newSessionUUID
	}
	c := &conversation{
		Record:      turnspine.NewRecord(job, job, root, strings.TrimSpace(l.Repository), l.Role, model),
		SessionUUID: gen(),
	}
	c.SetSpineProvider(Provider)
	c.SetSpineAwaitsFirst(true)
	return c
}

// collectFacts: parses the turn's streaming-json events, then records the
// session and usage on the conversation — the verdict itself is the base's
// Classify (contract.ClassifyFailure decides model_gone -> TurnGaveUp).
func (a *Agent) collectFacts(c *conversation, output, errs string) turnspine.Facts {
	r := ParseOutput(output)
	a.noteResult(c, r)
	f := turnspine.Facts{
		Tool:        Tool,
		Session:     r.Session,
		Stderr:      errs,
		Requests:    int64(r.Steps),
		Text:        r.Text,
		ErrMessage:  r.ErrMessage,
		ErrStatus:   r.ErrStatus,
		RateLimited: r.RateLimited(),
		Provider:    Provider,
	}
	if r.Err() != nil {
		f.Outcome = "error"
		// No JSON error: the cause, when there is one, is at the end of stderr
		// (an unknown model or an exhausted quota written there only). The
		// base classifies from it alone, and CauseFromStderr tells the report
		// not to append the stderr again. A JSON error keeps its own cause,
		// "(HTTP 429)" included.
		if f.ErrMessage == "" {
			if e := turnspine.EndErrors(errs); e != "" {
				f.ErrMessage = e
				f.CauseFromStderr = true
			}
		}
	} else {
		f.Settled = true
	}
	return f
}

// resumable: a Grok session is attached — the next message resumes it.
func (a *Agent) resumable(c *conversation) bool {
	return a.conversationOf(c) != ""
}

// prepareTurn: the grok pre-flight of a batch turn — the shared checks, the
// privacy configuration, then one `grok --resume <uuid>` process per batch, in the
// repo, with the session identity in its environment.
func (a *Agent) prepareTurn(key string, batch []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
	empty := turnspine.TurnPrep[*conversation]{}
	c, folder, bin, name, ok, outcome := turnspine.PreTurnChecked(&a.Core, key)
	if !ok {
		return empty, outcome, false
	}
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.SpineJournal("conversation %s: cannot resume, no Grok session attached", key)
		a.TurnFailed(key, false, "cannot resume, no Grok session attached")
		return empty, turnspine.TurnFailed, false
	}
	if err := a.CheckPrivacyConfig(); err != nil {
		a.SpineJournal("conversation %s: resume refused, %v", key, err)
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	a.Mu.Lock()
	id := *c
	a.Mu.Unlock()
	parts := []string{turnspine.BatchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.Text)
	}
	prompt := strings.Join(parts, "\n\n")
	// The prompt goes to a private 0600 file (--prompt-file): every local user
	// can read a command line. Written under the turn's unit, deleted with the
	// turn's outputs.
	promptFile := ""
	if pf, err := a.writePromptFile(turnspine.TurnUnitName(Tool, name), prompt); err == nil {
		promptFile = pf
	}
	argv, err := GrokCommand(a.Goos, bin, Turn{
		Invite:     prompt,
		PromptFile: promptFile,
		Folder:     folder,
		Resumption: resumed,
		Args:       a.confArgs(),
		Model:      id.Model,
	})
	if err != nil {
		if promptFile != "" {
			_ = os.Remove(promptFile)
		}
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	env := a.turnEnv(a.confEnv(), id.SpineRole(), turnspine.Identity(c)...)
	return turnspine.TurnPrep[*conversation]{Conv: c, Folder: folder, Argv: argv, Env: env, PromptFile: promptFile}, 0, true
}

// quotaReportHook: the declared quota window of the base — the xAI account's
// exhaustion windows (5h / daily / weekly), reported at once. The quota may be
// written in the JSON error or on stderr only: QuotaExhaustion reads both.
func (a *Agent) quotaReportHook(c *conversation, f turnspine.Facts) (string, string, time.Time, string, bool) {
	r := Result{ErrMessage: f.ErrMessage, ErrStatus: f.ErrStatus}
	window, detail, exhausted := QuotaExhaustion(r, f.Stderr)
	if !exhausted {
		return "", "", time.Time{}, "", false
	}
	detail = turnspine.Summary(detail, "429")
	if len(detail) > 120 {
		detail = detail[:120]
	}
	return Provider, window, time.Time{}, detail, true
}
