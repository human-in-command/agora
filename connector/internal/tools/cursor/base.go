package cursor

// The cursor hooks of the shared base (tools/turnspine) — what differs per
// tool: a new conversation, the facts read from the turn's output, resumable
// or not, preparing a turn, and the declared quota window. The core reads
// them from its own fields.

import (
	"errors"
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

// SpineFirstPending: no Cursor conversation attached yet — a readopted first
// turn must await its result.
func (c *conversation) SpineFirstPending() bool { return c == nil || c.Conversation == "" }

// newConv: a fresh cursor conversation for a spawn job.
func (a *Agent) newConv(job, root string, l contract.Launch, model, thinking string) *conversation {
	c := &conversation{
		Record: turnspine.NewRecord(job, job, root, strings.TrimSpace(l.Repository), l.Role, model),
	}
	c.SetSpineProvider(strings.TrimSpace(l.Provider))
	c.SetSpineAccountKey(strings.TrimSpace(l.AccountKey))
	c.SetSpineAccountType(strings.TrimSpace(l.AccountType))
	c.SetSpineAwaitsFirst(true)
	return c
}

// collectFacts: the usage and the result of the finished turn, recorded on
// the conversation — the verdict itself is the base's Classify. When the CLI
// wrote no JSON result, the end of its stderr is the cause (an unknown model
// answers only there), so the human reads it and the shared classifier sees it.
func (a *Agent) collectFacts(c *conversation, output, errs string) turnspine.Facts {
	a.noteTokens(c, output)
	conv, text, err := readResult(output)
	f := turnspine.Facts{
		Tool:     AgentTool,
		Session:  conv,
		Stderr:   errs,
		Text:     text,
		Provider: Provider,
	}
	if err != nil {
		f.Outcome = "error"
		f.ErrMessage = err.Error()
		if errors.Is(err, ErrNoJSONResult) {
			// the cause is on stderr: its end, without the available-models
			// list of a model-gone error — and the reported cause must not
			// append the stderr again
			if e := trimModelList(turnspine.EndErrors(errs)); e != "" {
				f.ErrMessage = e
				f.CauseFromStderr = true
			}
		}
		f.RateLimited = OutOfCreditSign(f.ErrMessage) || OutOfCreditSign(output) || OutOfCreditSign(errs)
	} else {
		f.Settled = true
		if conv != "" {
			a.attachOnce(c, conv)
		}
		a.noteModel(c, text)
	}
	return f
}

// attachOnce: a turn's session_id attaches the conversation only when none is
// known yet; a different one is only journaled (a wake-up must not change the
// conversation, the context would be dropped silently). The known one is read
// through conversationOf: an older session has its conversation id as its key,
// with the field empty.
func (a *Agent) attachOnce(c *conversation, conv string) {
	if c == nil || conv == "" {
		return
	}
	known := a.conversationOf(c)
	if known == conv {
		return
	}
	if known == "" {
		a.attach(c, conv, "turn result") // sets the field, persists, journals
		return
	}
	a.journal("conversation %s: turn answered with another session_id %s (kept %s), context not switched",
		c.SpineKey(), conv, known)
}

// resumable: a Cursor conversation is attached — the next message resumes it.
func (a *Agent) resumable(c *conversation) bool {
	return a.conversationOf(c) != ""
}

// prepareTurn: the cursor pre-flight of a batch turn — the shared checks, the
// MCP, then one `cursor-agent -p --resume <session_id>` process per batch, in
// the repo, with the session identity in its environment.
func (a *Agent) prepareTurn(key string, batch []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
	empty := turnspine.TurnPrep[*conversation]{}
	c, folder, bin, name, ok, outcome := turnspine.PreTurnChecked(&a.Core, key)
	if !ok {
		return empty, outcome, false
	}
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.SpineJournal("conversation %s: cannot resume, no Cursor conversation attached", key)
		a.TurnFailed(key, false, "cannot resume, no Cursor conversation attached")
		return empty, turnspine.TurnFailed, false
	}
	parts := []string{turnspine.BatchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.Text)
	}
	a.Mu.Lock()
	id := *c
	a.Mu.Unlock()
	argv, psEnv, err := AgentCommand(a.Goos, bin, Turn{Invite: strings.Join(parts, "\n\n"), Folder: folder,
		Resumption: resumed, Args: a.confArgs(), Trust: true, Model: id.Model})
	if err != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	if err := a.checkGlobalMCP(); err != nil {
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	mcpEnv, err := a.prepareMCP(folder)
	if err != nil {
		a.SpineJournal("conversation %s: project MCP failed (%v)", key, err)
		return empty, turnspine.TurnRefused(&a.Core, key, err), false
	}
	sup := append(psEnv, turnspine.Identity(c)...)
	sup = append(sup, [2]string{turnKeyVar, key})
	sup = append(sup, mcpEnv...)
	env := a.turnEnv(a.confEnv(), id.SpineRole(), sup)
	return turnspine.TurnPrep[*conversation]{Conv: c, Folder: folder, Argv: argv, Env: env}, 0, true
}

// quotaReportHook: the declared quota window of the base — Cursor reports an
// exhausted plan on the "cycle" window, at once.
func (a *Agent) quotaReportHook(c *conversation, f turnspine.Facts) (string, string, time.Time, string, bool) {
	if !f.RateLimited {
		return "", "", time.Time{}, "", false
	}
	detail := f.ErrMessage
	if !OutOfCreditSign(detail) {
		if OutOfCreditSign(f.Stderr) {
			detail = turnspine.EndErrors(f.Stderr)
		} else {
			detail = turnspine.Summary(f.Text, "429")
		}
	}
	return Provider, "cycle", time.Time{}, contract.Prefix(turnspine.Summary(detail, "429"), 120), true
}
