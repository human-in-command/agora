package pi

// The pi delivery: the batch queue itself lives in the shared spine
// (tools/turnspine); this file holds what is pi-only — opening the queue,
// running one batch as a `pi --mode json --session-id` turn, the prompt-size
// batching, and the liveness pulse.

import (
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// -- delivery ----------------------------------------------------------------------------------

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil || c.Terminated {
		return nil, contract.NewRefusal("pi conversation unknown or ended")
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

func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

// entry: one queued message, in the pi prompt batching's terms.
type entry struct {
	id     string
	thread string
	text   string
}

// FitBatch: the pi prompt-size batching (prompt.go).
func (a *Agent) FitBatch(file []turnspine.Entry) ([]turnspine.Entry, []turnspine.Entry, string) {
	in := make([]entry, len(file))
	for i, e := range file {
		in[i] = entry{id: e.ID, thread: e.Thread, text: e.Text}
	}
	b, w, note := batchThatFits(in, batchBudget(a.goos), a.goos)
	outB, outW := make([]turnspine.Entry, len(b)), make([]turnspine.Entry, len(w))
	for i, e := range b {
		outB[i] = turnspine.Entry{ID: e.id, Thread: e.thread, Text: e.text}
	}
	for i, e := range w {
		outW[i] = turnspine.Entry{ID: e.id, Thread: e.thread, Text: e.text}
	}
	return outB, outW, note
}

// turnPlan: everything decided before the turn process starts.
type turnPlan struct {
	c      *conversation
	folder string
	role   string
	id     conversation
	argv   []string
}

// RunBatch: one batch as a `pi --mode json --session-id <job>` turn. Returns
// a turnspine.Turn* outcome for the shared queue.
func (a *Agent) RunBatch(key string, batch []turnspine.Entry) int {
	file := make([]entry, len(batch))
	for i, e := range batch {
		file[i] = entry{id: e.ID, thread: e.Thread, text: e.Text}
	}
	plan, outcome, ok := a.planTurn(key, file)
	if !ok {
		return outcome
	}
	sup := identity(&plan.id)
	startedAt := time.Now()
	t, detached, err := a.launchProcess(plan.argv, plan.folder, a.turnEnv(a.confEnv(), plan.role, sup...), turnUnitName(&plan.id))
	if err != nil {
		a.journal("conversation %s: turn failed to start (%v)", key, err)
		a.TurnFailed(key, false, err.Error())
		return turnspine.TurnFailed
	}
	a.mu.Lock()
	if plan.c.turn != nil || plan.c.Terminated {
		a.mu.Unlock()
		_ = t.Stop()
		abandonFiles(t)
		return turnspine.TurnWaiting
	}
	a.mu.Unlock()
	var ids []string
	for _, e := range file {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	a.memorize(plan.c, t, detached, false, ids, startedAt)
	defer a.eraseTurn(plan.c, t)
	a.journal("conversation %s: turn started (session %s)", key, plan.id.Key)
	return a.reportTurn(plan, t, file, startedAt)
}

// planTurn: the pre-flight of a turn. ok=false with the outcome to return
// when the turn must not start.
func (a *Agent) planTurn(key string, batch []entry) (plan turnPlan, outcome int, ok bool) {
	a.mu.Lock()
	c := a.convs[key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return turnPlan{}, turnspine.TurnAbandon, false
	}
	if a.turnBusy(c) {
		a.mu.Unlock()
		return turnPlan{}, turnspine.TurnWaiting, false
	}
	folder, role := c.Folder, c.Role
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = a.deliveriesSid(key)
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: pi not found, delivery deferred", key)
		a.TurnFailed(key, false, "pi not found, delivery deferred")
		return turnPlan{}, turnspine.TurnFailed, false
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		return turnPlan{}, a.turnRefused(key, err), false
	}
	if err := a.approved(mainTree); err != nil {
		a.journal("conversation %s: turn deferred, %v", key, err)
		a.TurnFailed(key, false, err.Error())
		return turnPlan{}, turnspine.TurnFailed, false
	}
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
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
		return turnPlan{}, a.turnRefused(key, err), false
	}
	return turnPlan{c: c, folder: folder, role: role, id: id, argv: argv}, 0, true
}

// turnRefused: journals and reports a pre-flight refusal.
func (a *Agent) turnRefused(key string, err error) int {
	a.journal("conversation %s : %v", key, err)
	a.TurnFailed(key, false, err.Error())
	return turnspine.TurnFailed
}

// reportTurn: folds the finished turn's result in and reports it.
func (a *Agent) reportTurn(plan turnPlan, t currentTurn, batch []entry, startedAt time.Time) int {
	c := plan.c
	output, errTurn := t.Result()
	code := exitCode(errTurn)
	a.mu.Lock()
	if c.turn == t {
		c.turn = nil
	}
	finished := c.Terminated
	a.mu.Unlock()
	if finished {
		a.journal("conversation %s: turn finished (%s)", plan.id.Key, code)
		return turnspine.TurnAbandon
	}
	errs := t.Errors()
	r := a.collectResult(c, output, errs, errTurn, startedAt)
	a.mu.Lock()
	if r.LastTool != "" {
		c.LastTool = r.LastTool
	}
	a.mu.Unlock()
	a.persist()
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%w (%s)", err, code), errs)
		a.journal("conversation %s: turn failed (%s), %d message(s) requeued: %v",
			plan.id.Key, code, len(batch), contract.JournalCause(err.Error()))
		if !r.RateLimited() {
			a.TurnFailed(plan.id.Key, false, err.Error())
		}
		return turnspine.TurnFailed
	}
	a.journal("conversation %s: turn completed (%s, %s)", plan.id.Key, code, a.saidReply(c, r.Text))
	a.TurnSucceeded(plan.id.Key)
	return turnspine.TurnEntered
}

// deliveriesSid: the session number the open queue holds for this key.
func (a *Agent) deliveriesSid(key string) int64 {
	if q, ok := a.deliveries.ByKey(key).(*turnspine.Queue[*conversation]); ok {
		return q.SessionID()
	}
	return 0
}

// Pulse: the queue's liveness, pi's terms.
func (a *Agent) Pulse(key string) (bool, string, bool) {
	a.mu.Lock()
	c := a.convs[key]
	finished := c == nil || c.Terminated
	inTurn := !finished && a.turnBusy(c)
	a.mu.Unlock()
	if finished {
		return false, "conversation " + key + " ended by Odea", true
	}
	if inTurn {
		return true, "turn in progress", false
	}
	return true, "conversation resumed by connector on each message", false
}

// DetailText: how pi delivers, one line without secret.
func (a *Agent) DetailText() string {
	return "by the machine connector: each message batch is one pi --mode json turn resuming the session (--session-id)"
}

var (
	_ contract.Tool                    = (*Agent)(nil)
	_ contract.Launches                = (*Agent)(nil)
	_ contract.Terminates              = (*Agent)(nil)
	_ contract.Delivers                = (*Agent)(nil)
	_ contract.ReadsContext            = (*Agent)(nil)
	_ contract.ReadsModel              = (*Agent)(nil)
	_ contract.ReadsTurnState          = (*Agent)(nil)
	_ contract.ReadsActivity           = (*Agent)(nil)
	_ contract.ReadsTokens             = (*Agent)(nil)
	_ contract.ReportsExhaustedPlan    = (*Agent)(nil)
	_ contract.ModelCatalog            = (*Agent)(nil)
	_ contract.AccountProvider         = (*Agent)(nil)
	_ contract.MultiAccountCatalog     = (*Agent)(nil)
	_ contract.TurnsInFlight           = (*Agent)(nil)
	_ contract.ResumesTurns            = (*Agent)(nil)
	_ contract.DeclaredByConnector     = (*Agent)(nil)
	_ contract.WelcomeSheetByConnector = (*Agent)(nil)
	_ contract.TrustByConnector        = (*Agent)(nil)
	_ contract.RepositoryApproval      = (*Agent)(nil)
	_ contract.ApprovalJudge           = (*Agent)(nil)
	_ contract.DeclarationFields       = (*Agent)(nil)
	_ contract.IdentificationHints     = (*Agent)(nil)
	_ contract.ToolGaps                = (*Agent)(nil)
	_ contract.DeliveryProperties      = (*Agent)(nil)
	_ contract.TestedRange             = (*Agent)(nil)
)
