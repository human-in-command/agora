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
		return l.acpStartFailed(c, err)
	}

	stepBefore := a.lastTranscriptStep(sessionID)
	promptID := nextPromptID()
	a.beginACPTurn(c, promptID, false, ids, stepBefore)

	run := &acpTurnRun{l: l, c: c, m: m, promptID: promptID, sessionID: sessionID, ids: ids, batch: batch}
	ch, err := m.Prompt(promptID, sessionID, text, run.confirm)
	if err != nil {
		return l.acpSendFailed(c, m, promptID, len(ids), err)
	}
	a.journal("conversation %s: acp turn started (conversation %s)", l.key, sessionID)

	a.inBackground(func() { run.settle(ch) })
	return turnInFlight
}

// acpStartFailed: the ACP server could not be started or resumed.
func (l *agentDelivery) acpStartFailed(c *conversation, err error) int {
	a := l.tool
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

// acpSendFailed: `session/prompt` could not be sent.
func (l *agentDelivery) acpSendFailed(c *conversation, m acpEngine, promptID int64, count int, err error) int {
	a := l.tool
	a.finishACPTurn(c, promptID)
	m.Close()
	a.forgetACPEngine(c, m)
	if a.GaveUpOnModelGone(l.key, false, err.Error()) {
		a.journal("conversation %s: acp prompt send failed, model gone (%v), %d message(s) dropped", l.key, contract.JournalCause(err.Error()), count)
		return turnAbandon
	}
	a.journal("conversation %s: acp prompt send failed (%v), %d message(s) requeued", l.key, contract.JournalCause(err.Error()), count)
	a.TurnFailed(l.key, false, err.Error())
	return turnFailed
}

// acpTurnRun: one prompt sent on an ACP server, from its sending to its settlement.
type acpTurnRun struct {
	l         *agentDelivery
	c         *conversation
	m         acpEngine
	promptID  int64
	sessionID string
	ids       []string
	batch     []entry
	seenEntry atomic.Bool
	evicted   bool
}

// confirm: the messages entered the model (once).
func (r *acpTurnRun) confirm() {
	if r.seenEntry.CompareAndSwap(false, true) {
		r.l.confirmACPEntry(r.ids)
	}
}

// settle: waits for the response of the prompt and settles the turn.
func (r *acpTurnRun) settle(ch <-chan acpPromptResponse) {
	a := r.l.tool
	defer func() {
		if r.evicted {
			a.finishEvictedACPTurn(r.c, r.promptID)
			return
		}
		a.finishACPTurn(r.c, r.promptID)
		a.mu.Lock()
		stillActive := r.c.inACPTurn
		a.mu.Unlock()
		if !stillActive {
			r.l.restart()
		}
	}()
	resp := <-ch
	a.mu.Lock()
	finished := r.c.Terminated
	replaces := r.c.lastACPPromptID > r.promptID
	a.mu.Unlock()
	if finished {
		r.l.releaseInFlight(r.batch)
		return
	}
	if resp.Err != nil {
		r.failed(resp.Err, replaces)
		return
	}
	r.confirm()
	a.TurnSucceeded(r.l.key)
	r.l.releaseInFlight(r.batch)
	a.noteACPTokens(r.c, resp.Usage)
	a.noteModel(r.c)
	a.journal("conversation %s: acp turn completed (conversation %s, %s)", r.l.key, r.sessionID, a.saidReply(r.c, resp.Text))
}

func (r *acpTurnRun) failed(err error, replaces bool) {
	l, a := r.l, r.l.tool
	if !r.m.Alive() {
		r.evicted = a.liveACPRelay(r.c)
		a.forgetACPEngineIfDead(r.c, r.m)
	}
	if replaces {
		// This prompt had already finished its model step in transcript.jsonl when a
		// later steering replaced it: its messages did enter, never stack them again nor
		// penalize the queue.
		r.confirm()
		l.releaseInFlight(r.batch)
		return
	}
	if r.evicted {
		l.releaseInFlight(r.batch)
		return
	}
	if a.GaveUpOnModelGone(l.key, false, err.Error()) {
		a.journal("conversation %s: acp turn failed, model gone (conversation %s), %d message(s) dropped: %v",
			l.key, r.sessionID, len(r.ids), contract.JournalCause(err.Error()))
		l.releaseInFlight(r.batch)
		return
	}
	if !OutOfCreditSign(err.Error()) {
		a.TurnFailed(l.key, false, err.Error())
	} else {
		a.noteOutOfCredit(err.Error())
	}
	a.journal("conversation %s: acp turn failed (conversation %s), %d message(s): %v",
		l.key, r.sessionID, len(r.ids), contract.JournalCause(err.Error()))
	l.failInFlightACP(r.batch, r.seenEntry.Load())
}

// noteOutOfCredit: tells the plan listener the Google 5h window is exhausted.
func (a *Agent) noteOutOfCredit(detail string) {
	a.mu.Lock()
	cb := a.onPlan
	a.mu.Unlock()
	if cb == nil {
		return
	}
	if len(detail) > 120 {
		detail = detail[:120]
	}
	cb("google", "5h", time.Time{}, detail)
}
