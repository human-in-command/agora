package gemini

import (
	"sync/atomic"
	"time"

	"agora/connector/internal/contract"
)

// noteACPContext: updates the context fill live on each `usage_update`
// notification of agy acp.
func (a *Agent) noteACPContext(c *conversation, used int64) {
	if used <= 0 {
		return
	}
	a.mu.Lock()
	if c.Tokens == nil {
		c.Tokens = &geminiTokens{}
	}
	c.Tokens.Context = used
	c.Tokens.ContextAt = nowISO()
	a.mu.Unlock()
}

// noteACPTokens: adds the tokens consumed by a finished `session/prompt`
// (already a per-turn delta in `agy acp`) and persists the state. The last
// transcript step is read outside a.mu (snapshot, disk I/O, reconcile).
func (a *Agent) noteACPTokens(c *conversation, u *acpPromptUsage) {
	a.mu.Lock()
	conv := c.Conversation
	a.mu.Unlock()

	lastStep := -1
	if conv != "" {
		lastStep = a.lastTranscriptStep(conv)
	}

	a.mu.Lock()
	if c.Tokens == nil {
		c.Tokens = &geminiTokens{}
	}
	if u != nil {
		c.Tokens.Input += u.InputTokens
		c.Tokens.Output += u.OutputTokens + u.ThoughtTokens
		c.Tokens.CacheRead += u.CachedReadTokens
		c.Tokens.CacheWrite += u.CachedWriteTokens
		c.Tokens.Turns++
	}
	// Reconcile: the per-turn usage confirms all steps of the turn already
	// reported live through transcript.jsonl; accumulated steps at or below
	// the confirmed floor leave the accumulator (each token counted once).
	if c.Conversation == conv && lastStep >= 0 {
		if c.LastConfirmedStep == nil || *c.LastConfirmedStep < lastStep {
			c.LastConfirmedStep = &lastStep
		}
		floor := -1
		if c.LastConfirmedStep != nil {
			floor = *c.LastConfirmedStep
		}
		for step := range c.inFlightSteps {
			if step <= floor {
				delete(c.inFlightSteps, step)
			}
		}
	}
	if c.acp != nil {
		if used, at := c.acp.LastContext(); used > 0 {
			c.Tokens.Context = used
			c.Tokens.ContextAt = at
		}
	}
	a.mu.Unlock()
	a.persist()
}

var lastGlobalPromptID atomic.Int64

func advanceSeq(seq *atomic.Int64, id int64) {
	for {
		cur := seq.Load()
		if id <= cur || seq.CompareAndSwap(cur, id) {
			return
		}
	}
}

func advancePromptID(id int64) {
	advanceSeq(&lastGlobalPromptID, id)
}

// nextPromptID: a strictly monotonic JSON-RPC identifier (including beyond
// 1000 calls within the same millisecond, or if the NTP clock goes backwards),
// essential so that `handleUpdate` always routes to the latest prompt.
func nextPromptID() int64 {
	base := time.Now().UnixMilli() * 1000
	for {
		prev := lastGlobalPromptID.Load()
		next := base
		if next <= prev {
			next = prev + 1
		}
		if lastGlobalPromptID.CompareAndSwap(prev, next) {
			return next
		}
	}
}

func (a *Agent) beginACPTurn(c *conversation, promptID int64, first bool, ids []string, stepBefore int) {
	a.mu.Lock()
	c.inACPTurn = true
	c.promptIDACP = promptID
	if promptID > c.lastACPPromptID {
		c.lastACPPromptID = promptID
	}
	c.acpStepBefore = stepBefore
	// Pre-upgrade baseline: a session that already has confirmed turns but no
	// confirmed step floor must not re-count its historical transcript as in
	// flight; stepBefore (observed just before this prompt) becomes that
	// floor (persisted below with the turn state).
	if c.LastConfirmedStep == nil && c.Tokens != nil && c.Tokens.Turns > 0 && stepBefore >= 0 {
		sb := stepBefore
		c.LastConfirmedStep = &sb
	}
	c.TurnSince = nowISO()
	c.acpMessages = append([]string(nil), ids...)
	if c.ACPRelay != nil {
		sa := stepBefore
		c.ACPRelay.InFlightTurn = true
		c.ACPRelay.First = first
		c.ACPRelay.PromptID = promptID
		c.ACPRelay.StepBefore = &sa
		c.ACPRelay.InFlightMessages = append([]string(nil), ids...)
	}
	a.mu.Unlock()
	a.persist()
}

func (a *Agent) finishACPTurn(c *conversation, promptID int64) {
	a.mu.Lock()
	conv := c.Conversation
	matches := promptID == 0 || c.promptIDACP == promptID
	a.mu.Unlock()

	endStep := -1
	if matches && conv != "" {
		endStep = a.lastTranscriptStep(conv)
	}

	a.mu.Lock()
	modified := false
	// if a new session/prompt (ACP steering) has already replaced `promptID` while it
	// was waiting for a background task, closing the old `promptID` never lowers the
	// state of the new one (and if the new one has already finished too, does not
	// rewrite `TurnEnd`).
	if promptID == 0 || c.promptIDACP == promptID {
		c.inACPTurn = false
		c.promptIDACP = 0
		c.acpStepBefore = -1
		c.acpMessages = nil
		c.TurnEnd = a.now().UTC().Format("2006-01-02T15:04:05.000000Z")
		if endStep >= 0 {
			sf := endStep
			c.TurnEndStep = &sf
		}
		modified = true
	}
	if c.ACPRelay != nil && c.ACPRelay.PromptID == promptID {
		c.ACPRelay.InFlightTurn = false
		c.ACPRelay.First = false
		c.ACPRelay.PromptID = 0
		c.ACPRelay.StepBefore = nil
		c.ACPRelay.InFlightMessages = nil
		modified = true
	}
	a.mu.Unlock()
	if modified {
		a.persist()
	}
}

// finishEvictedACPTurn: only cleans the in-memory state of a turn when our relay
// socket has been evicted by a new connector while the detached relay and
// `agy acp` are still alive (never touches `gemini_agy.json`).
func (a *Agent) finishEvictedACPTurn(c *conversation, promptID int64) {
	a.mu.Lock()
	if promptID == 0 || c.promptIDACP == promptID {
		c.inACPTurn = false
		c.promptIDACP = 0
		c.acpStepBefore = -1
		c.acpMessages = nil
	}
	a.mu.Unlock()
}

// noteACPInjection: called when `PostInvocation` injects messages
// (`force_continue`) into an active ACP turn. Moves `acpStepBefore` forward so
// that a following message arriving a few milliseconds later does not take the
// `PLANNER_RESPONSE` preceding the hook for the end of a turn at rest.
func (a *Agent) noteACPInjection(c *conversation) {
	if c == nil {
		return
	}
	a.mu.Lock()
	inTurn := c.inACPTurn && !c.Terminated
	promptID := c.promptIDACP
	conv := c.Conversation
	a.mu.Unlock()
	if !inTurn || conv == "" {
		return
	}
	path := a.transcriptPath(conv)
	if path == "" {
		return
	}
	working, _, lastStep, known := TranscriptActivityAndStep(readQueue(path, 128<<10))
	if !known || lastStep < 0 {
		return
	}
	target := lastStep
	if working {
		target = lastStep + 1
	}
	modified := false
	a.mu.Lock()
	if c.inACPTurn && c.promptIDACP == promptID && target > c.acpStepBefore {
		c.acpStepBefore = target
		if c.ACPRelay != nil && c.ACPRelay.PromptID == promptID {
			sa := target
			c.ACPRelay.StepBefore = &sa
			modified = true
		}
	}
	a.mu.Unlock()
	if modified {
		a.persist()
	}
}

// acpTurn: delivers a batch of messages through `session/prompt` on the
// conversation's ACP server (started and resumed by `session/resume` if it was not
// running yet; or sent as steering if the previous prompt was waiting for a
// background task).
//
// Double steering fix: once the `session/prompt` is sent, waiting for the
// JSON-RPC response (`<-ch`) runs in the background (`a.inBackground`) rather than
// blocking `agentDelivery.push` (`l.inProgress = true`). While the model runs its
// active step, `busyForDelivery` is true and protects the current turn; as soon
// as the model writes `Done.` while a background task holds `<-ch`, a 2nd, 3rd…
// Nth steering goes out at once.
func (l *agentDelivery) acpTurn(c *conversation, bin, folder, role, text string, ids []string, batch []entry) int {
	a := l.tool
	m, sessionID, err := a.ensureACPEngine(c, bin, folder, role, a.confArgs(), a.confEnv(), nil)
	if err != nil {
		a.mu.Lock()
		finished := c.Terminated
		a.mu.Unlock()
		if finished {
			return turnAbandon
		}
		a.journal("conversation %s: acp resume failed (%v)", l.key, contract.JournalCause(err.Error()))
		if a.GaveUpOnModelGone(l.key, false, err.Error()) {
			return turnAbandon // model gone: the batch is dropped, not requeued
		}
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}

	stepBefore := a.lastTranscriptStep(sessionID)
	promptID := nextPromptID()
	a.beginACPTurn(c, promptID, false, ids, stepBefore)

	var seenEntry atomic.Bool
	confirm := func() {
		if seenEntry.CompareAndSwap(false, true) {
			l.confirmACPEntry(ids)
		}
	}
	ch, err := m.Prompt(promptID, sessionID, text, confirm)
	if err != nil {
		a.finishACPTurn(c, promptID)
		m.Close()
		a.forgetACPEngine(c, m)
		if a.GaveUpOnModelGone(l.key, false, err.Error()) {
			a.journal("conversation %s: acp prompt send failed, model gone (%v), %d message(s) dropped", l.key, contract.JournalCause(err.Error()), len(ids))
			return turnAbandon
		}
		a.journal("conversation %s: acp prompt send failed (%v), %d message(s) requeued", l.key, contract.JournalCause(err.Error()), len(ids))
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	a.journal("conversation %s: acp turn started (conversation %s)", l.key, sessionID)

	a.inBackground(func() {
		evicted := false
		defer func() {
			if evicted {
				a.finishEvictedACPTurn(c, promptID)
				return
			}
			a.finishACPTurn(c, promptID)
			a.mu.Lock()
			stillActive := c.inACPTurn
			a.mu.Unlock()
			if !stillActive {
				l.restart()
			}
		}()
		resp := <-ch
		a.mu.Lock()
		finished := c.Terminated
		replaces := c.lastACPPromptID > promptID
		a.mu.Unlock()
		if finished {
			l.releaseInFlight(batch)
			return
		}
		if resp.Err != nil {
			if !m.Alive() {
				evicted = a.liveACPRelay(c)
				a.forgetACPEngineIfDead(c, m)
			}
			if replaces {
				// This prompt had already finished its model step in transcript.jsonl when a
				// later steering replaced it: its messages did enter, never stack them again nor
				// penalize the queue.
				confirm()
				l.releaseInFlight(batch)
				return
			}
			if evicted {
				l.releaseInFlight(batch)
				return
			}
			if a.GaveUpOnModelGone(l.key, false, resp.Err.Error()) {
				a.journal("conversation %s: acp turn failed, model gone (conversation %s), %d message(s) dropped: %v",
					l.key, sessionID, len(ids), contract.JournalCause(resp.Err.Error()))
				l.releaseInFlight(batch)
				return
			}
			if !OutOfCreditSign(resp.Err.Error()) {
				a.TurnFailed(l.key, false, resp.Err.Error())
			} else {
				a.mu.Lock()
				cb := a.onPlan
				a.mu.Unlock()
				if cb != nil {
					detail := resp.Err.Error()
					if len(detail) > 120 {
						detail = detail[:120]
					}
					cb("google", "5h", time.Time{}, detail)
				}
			}
			a.journal("conversation %s: acp turn failed (conversation %s), %d message(s): %v",
				l.key, sessionID, len(ids), contract.JournalCause(resp.Err.Error()))
			l.failInFlightACP(batch, seenEntry.Load())
			return
		}
		confirm()
		a.TurnSucceeded(l.key)
		l.releaseInFlight(batch)
		a.noteACPTokens(c, resp.Usage)
		a.noteModel(c)
		a.journal("conversation %s: acp turn completed (conversation %s, %s)", l.key, sessionID, a.saidReply(c, resp.Text))
	})
	return turnInFlight
}
