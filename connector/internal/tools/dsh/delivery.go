package dsh

// The dsh delivery: the batch queue itself lives in the shared spine
// (tools/turnspine); this file holds what is dsh-only — opening the queue,
// running one batch as a `dsh headless --json [--session-id <id>]` turn, the
// prompt-size batching, and the liveness pulse.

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
		return nil, contract.NewRefusal("dsh conversation unknown or ended")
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

// FitBatch: the shared prompt-size batching (turnspine), over the queue's
// entries directly.
func (a *Agent) FitBatch(file []turnspine.Entry) ([]turnspine.Entry, []turnspine.Entry, string) {
	return turnspine.BatchThatFits(file, turnspine.BatchBudget(a.goos), a.goos)
}

// turnPlan: everything decided before the turn process starts. env is the
// checked turn environment — what is checked is what runs.
type turnPlan struct {
	c      *conversation
	folder string
	id     conversation
	argv   []string
	env    []string
}

// RunBatch: one batch as a `dsh headless --json` turn resuming the dsh session
// (`--session-id` — always known here: a conversation whose first turn never
// reached its first `session` event is abandoned in planTurn, never relaunched
// fresh without its brief). The process runs with the very environment
// planTurn checked. Returns a turnspine.Turn* outcome.
func (a *Agent) RunBatch(key string, batch []turnspine.Entry) int {
	plan, outcome, ok := a.planTurn(key, batch)
	if !ok {
		return outcome
	}
	startedAt := time.Now()
	t, detached, err := a.launchProcess(plan.argv, plan.folder, plan.env, turnUnitName(&plan.id))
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
	for _, e := range batch {
		if e.ID != "" {
			ids = append(ids, e.ID)
		}
	}
	a.memorize(plan.c, t, detached, false, ids, startedAt)
	defer a.eraseTurn(plan.c, t)
	a.journal("conversation %s: turn started (session %s)", key, plan.id.SessionID)
	return a.reportTurn(plan, t, batch, startedAt)
}

// planTurn: the pre-flight of a turn. ok=false with the outcome to return
// when the turn must not start.
func (a *Agent) planTurn(key string, batch []turnspine.Entry) (plan turnPlan, outcome int, ok bool) {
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
	if c.SessionID == "" {
		// The first turn never reached its first `session` event: it was given
		// up, nothing is on disk. A fresh session is NEVER started without the
		// brief — the batch is abandoned, not run.
		a.mu.Unlock()
		a.journal("conversation %s: no dsh session id (the first turn gave up), batch abandoned", key)
		return turnPlan{}, turnspine.TurnAbandon, false
	}
	folder, role := c.Folder, c.Role
	provider := a.accountProvider
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = a.deliveriesSid(key)
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: dsh not found, delivery deferred", key)
		a.TurnFailed(key, false, "dsh not found, delivery deferred")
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
	if id.Model != "" {
		if p, _, ok := strings.Cut(id.Model, "/"); ok {
			provider = p
		}
	}
	guardEnv, rerr := a.routeEnv(a.turnEnv(a.confEnv(), role, identity(&id)...), provider)
	if rerr != nil {
		return turnPlan{}, a.turnRefused(key, rerr), false
	}
	if err := a.nodeGuard(bin, guardEnv); err != nil {
		return turnPlan{}, a.turnRefused(key, err), false
	}
	patch, err := a.writePatch(id.Key, id.Model)
	if err != nil {
		return turnPlan{}, a.turnRefused(key, err), false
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
		return turnPlan{}, a.turnRefused(key, err), false
	}
	return turnPlan{c: c, folder: folder, id: id, argv: argv, env: guardEnv}, 0, true
}

// turnRefused: journals and reports a pre-flight refusal.
func (a *Agent) turnRefused(key string, err error) int {
	a.journal("conversation %s : %v", key, err)
	a.TurnFailed(key, false, err.Error())
	return turnspine.TurnFailed
}

// reportTurn: folds the finished turn's result in and reports it.
func (a *Agent) reportTurn(plan turnPlan, t currentTurn, batch []turnspine.Entry, startedAt time.Time) int {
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
	if r.LastPhase != "" {
		c.LastPhase = r.LastPhase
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

// Pulse: the queue's liveness, dsh's terms.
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

// DetailText: how dsh delivers, one line without secret.
func (a *Agent) DetailText() string {
	return "by the machine connector: each message batch is one dsh headless --json turn resuming the session (--session-id)"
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
	_ contract.ToolGaps                = (*Agent)(nil)
	_ contract.DeliveryProperties      = (*Agent)(nil)
	_ contract.TestedRange             = (*Agent)(nil)
)
