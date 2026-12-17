package vibe

// The vibe delivery: the batch queue itself lives in the shared spine
// (tools/turnspine); this file holds what is vibe-only — opening the queue,
// running one batch as a `vibe --resume` turn, the prompt-size batching, and
// the liveness pulse.

import (
	"fmt"
	"os"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
	"agora/shared/apiv3"
)

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil || c.Terminated {
		return nil, contract.NewRefusal("vibe conversation unknown or ended")
	}
	q := turnspine.NewQueue(a, s.Key)
	if sig.WithSessionID {
		q.SetSID(sig.SessionID)
	} else if s.WithSessionID {
		q.SetSID(s.SessionID)
	}
	g := a.deliveries.Keep(s.Key, q)
	if qq, ok := g.(*turnspine.Queue[*conversation]); ok {
		qq.ResumeAcks()
	}
	return g, nil
}

// entry: one queued message, in the vibe prompt batching's terms.
type entry struct {
	id     string
	thread string
	text   string
}

func toEntries(batch []turnspine.Entry) []entry {
	out := make([]entry, len(batch))
	for i, e := range batch {
		out[i] = entry{id: e.ID, thread: e.Thread, text: e.Text}
	}
	return out
}

func fromEntries(batch []entry) []turnspine.Entry {
	out := make([]turnspine.Entry, len(batch))
	for i, e := range batch {
		out[i] = turnspine.Entry{ID: e.id, Thread: e.thread, Text: e.text}
	}
	return out
}

// FitBatch: the vibe prompt-size batching (prompt.go).
func (a *Agent) FitBatch(file []turnspine.Entry) ([]turnspine.Entry, []turnspine.Entry, string) {
	b, w, note := batchThatFits(toEntries(file), batchBudget(a.goos), a.goos)
	return fromEntries(b), fromEntries(w), note
}

// batchPlan: everything decided before the turn process starts.
type batchPlan struct {
	c         *conversation
	id        conversation
	resumed   string
	role      string
	argv      []string
	unit      string
	outputDir string
	sup       [][2]string
}

// planBatch: the pre-flight of a batch. ok=false with the outcome to return
// when the turn must not start.
func (a *Agent) planBatch(key string, file []entry) (plan batchPlan, outcome int, ok bool) {
	a.mu.Lock()
	c := a.convs[key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return batchPlan{}, turnspine.TurnAbandon, false
	}
	if a.turnBusy(c) {
		a.mu.Unlock()
		return batchPlan{}, turnspine.TurnWaiting, false
	}
	folder, role := c.Folder, c.Role
	a.mu.Unlock()
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.journal("conversation %s: cannot resume, no Vibe session attached", key)
		a.TurnFailed(key, false, "cannot resume, no Vibe session attached")
		return batchPlan{}, turnspine.TurnFailed, false
	}
	a.mu.Lock()
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = a.deliveriesSid(key)
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: vibe not found, delivery deferred", key)
		a.TurnFailed(key, false, "vibe not found, delivery deferred")
		return batchPlan{}, turnspine.TurnFailed, false
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		return batchPlan{}, a.refused(key, err), false
	}
	if err := a.approved(mainTree); err != nil {
		a.journal("conversation %s: resume deferred, %v", key, err)
		a.TurnFailed(key, false, err.Error())
		return batchPlan{}, turnspine.TurnFailed, false
	}
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range file {
		parts = append(parts, e.text)
	}
	_, caps := a.cliVersionAndCaps(bin)
	unit := turnUnitName(c)
	outputDir := ""
	if caps.OutputDir {
		outputDir = a.exportDirFor(unit)
	}
	argv, err := VibeCommand(a.goos, bin, Turn{
		Invite:               strings.Join(parts, "\n\n"),
		Folder:               folder,
		Resumption:           resumed,
		Args:                 a.confArgs(),
		Model:                id.Model,
		Thinking:             id.Thinking,
		OutputDir:            outputDir,
		MaxPrice:             a.confMaxPrice(),
		SupportsModelFlag:    caps.ModelFlag,
		SupportsOutputDir:    caps.OutputDir,
		SupportsThinkingFlag: caps.ThinkingFlag,
	})
	if err != nil {
		return batchPlan{}, a.refused(key, err), false
	}
	sup := identity(&id)
	if id.Model != "" && !caps.ModelFlag {
		sup = append(sup, [2]string{"VIBE_ACTIVE_MODEL", id.Model})
	}
	return batchPlan{c: c, id: id, resumed: resumed, role: role, argv: argv, unit: unit, outputDir: outputDir, sup: sup}, 0, true
}

// refused: journals and reports a pre-flight refusal.
func (a *Agent) refused(key string, err error) int {
	a.journal("conversation %s : %v", key, err)
	a.TurnFailed(key, false, err.Error())
	return turnspine.TurnFailed
}

// RunBatch: one batch as a `vibe --resume` turn, for the shared queue — the
// outcome in a BatchResult (vibe reads no retry facts from its output yet).
func (a *Agent) RunBatch(key string, batch []turnspine.Entry) turnspine.BatchResult {
	return turnspine.BatchResult{Outcome: a.runBatch(key, batch)}
}

// runBatch: one batch as a `vibe --resume` turn. Returns a turnspine.Turn*
// outcome.
func (a *Agent) runBatch(key string, batch []turnspine.Entry) int {
	file := toEntries(batch)
	plan, outcome, ok := a.planBatch(key, file)
	if !ok {
		return outcome
	}
	c := plan.c
	startedAt := time.Now()
	t, detached, err := a.launchProcess(plan.argv, c.Folder, a.turnEnv(a.confEnv(), plan.role, plan.sup), plan.unit)
	if err != nil {
		if plan.outputDir != "" {
			_ = os.RemoveAll(plan.outputDir)
		}
		a.journal("conversation %s: resume failed (%v)", key, err)
		a.TurnFailed(key, false, err.Error())
		return turnspine.TurnFailed
	}
	a.mu.Lock()
	if c.turn != nil || c.Terminated {
		a.mu.Unlock()
		_ = t.Stop()
		abandonFiles(t, plan.outputDir)
		return turnspine.TurnWaiting
	}
	a.mu.Unlock()
	var ids []string
	for _, e := range file {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	a.memorize(c, t, detached, false, ids, plan.outputDir, startedAt)
	defer a.eraseTurn(c, t)
	a.journal("conversation %s: resume turn started (session %s)", key, plan.resumed)
	output, errTurn := t.Result()
	code := exitCode(errTurn)
	a.mu.Lock()
	if c.turn == t {
		c.turn = nil
	}
	finished := c.Terminated
	a.mu.Unlock()
	if finished {
		a.journal("conversation %s: resume turn finished (%s, session %s)", key, code, plan.resumed)
		return turnspine.TurnAbandon
	}
	errs := t.Errors()
	r := a.collectResult(c, output, errs, errTurn, plan.outputDir, startedAt)
	a.noteResult(c, r)
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%w (%s)", err, code), errs)
		a.journal("conversation %s: resume turn failed (%s, session %s), %d message(s) requeued: %v",
			key, code, plan.resumed, len(file), contract.JournalCause(err.Error()))
		if contract.ClassifyFailure(err.Error()) == apiv3.TurnFailureModelGone {
			// the model is gone: the batch is dropped, not requeued
			a.TurnGaveUp(key, false, err.Error())
			return turnspine.TurnGaveUp
		}
		if !r.RateLimited() {
			a.TurnFailed(key, false, err.Error())
		}
		return turnspine.TurnFailed
	}
	a.journal("conversation %s: resume turn completed (%s, session %s, %s)", key, code, plan.resumed, a.saidReply(c, r.Text))
	a.TurnSucceeded(key)
	return turnspine.TurnEntered
}

// deliveriesSid: the session number the open queue holds for this key.
func (a *Agent) deliveriesSid(key string) int64 {
	if q, ok := a.deliveries.ByKey(key).(*turnspine.Queue[*conversation]); ok {
		return q.SessionID()
	}
	return 0
}

// Pulse: the queue's liveness, vibe's terms.
func (a *Agent) Pulse(key string) (bool, string, bool) {
	a.mu.Lock()
	c := a.convs[key]
	finished := c == nil || c.Terminated
	inTurn := !finished && a.turnBusy(c)
	a.mu.Unlock()
	if finished {
		return false, "conversation " + key + " ended by Odea", true
	}
	if a.conversationOf(c) != "" {
		return true, "conversation resumed by connector on each message", false
	}
	if inTurn {
		return true, "first turn in progress", false
	}
	return false, "launch " + key + ": first turn ended without a Vibe session to resume", false
}

// DetailText: how vibe delivers, one line without secret.
func (a *Agent) DetailText() string {
	return "by the machine connector: each message batch resumes the conversation (vibe --resume)"
}
