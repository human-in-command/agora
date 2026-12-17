package pi

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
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
	l := &agentDelivery{tool: a, key: s.Key}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	} else if s.WithSessionID {
		l.sid = s.SessionID
	}
	g := a.deliveries.Keep(s.Key, l)
	if la, ok := g.(*agentDelivery); ok {
		la.resumeAcks()
	}
	return g, nil
}

type entry struct {
	id     string
	thread string
	text   string
}

type agentDelivery struct {
	tool *Agent
	key  string

	mu             sync.Mutex
	sid            int64
	file           []entry
	entered        []string
	inProgress     bool
	restartPending bool
	closed         bool
	failures       int
	next           time.Time
}

func (l *agentDelivery) Deliver(text string, msg map[string]any) error {
	id, thread := "", ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			id = pyjson.Str(v)
		}
		if v, ok := msg["fil"]; ok && pyjson.Truthy(v) {
			thread = pyjson.Str(v)
		}
	}
	if id != "" && l.tool.alreadyAcked(l.key, id) {
		l.mu.Lock()
		l.entered = append(l.entered, id)
		l.mu.Unlock()
		l.tool.removeAck(l.key, id)
		return nil
	}
	l.mu.Lock()
	for _, e := range l.file {
		if id != "" && e.id == id {
			l.mu.Unlock()
			return nil
		}
	}
	for _, e := range l.entered {
		if id != "" && e == id {
			l.mu.Unlock()
			return nil
		}
	}
	l.file = append(l.file, entry{id, thread, text})
	l.mu.Unlock()
	l.restart()
	return nil
}

func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

func (l *agentDelivery) restart() { l.tool.inBackground(l.push) }

func (l *agentDelivery) push() {
	l.mu.Lock()
	if l.inProgress {
		l.restartPending = true
		l.mu.Unlock()
		return
	}
	if l.closed || len(l.file) == 0 || time.Now().Before(l.next) {
		l.mu.Unlock()
		return
	}
	l.restartPending = false
	batch, waits, note := batchThatFits(l.file, batchBudget(l.tool.goos), l.tool.goos)
	l.file = waits
	l.inProgress = true
	l.mu.Unlock()
	if note != "" {
		l.tool.journal("conversation %s : %s", l.key, note)
	}
	r := l.turn(batch)
	ok := r != turnFailed && r != turnWaiting
	l.mu.Lock()
	l.inProgress = false
	if r == turnWaiting && !l.closed {
		l.file = append(batch, l.file...)
		time.AfterFunc(resumeWait, l.push)
		if l.restartPending {
			l.restartPending = false
			l.restart()
		}
	} else if !ok && !l.closed {
		l.file = append(batch, l.file...)
		l.failures++
		d := 30 * time.Second << min(l.failures-1, 5)
		d = min(d, 10*time.Minute)
		l.next = time.Now().Add(d)
		time.AfterFunc(d, l.push)
	} else if r == turnEntered {
		l.failures, l.next = 0, time.Time{}
		for _, e := range batch {
			if e.id != "" {
				l.entered = append(l.entered, e.id)
			}
		}
	}
	rest := len(l.file) > 0 && ok
	l.mu.Unlock()
	if rest {
		l.restart()
	}
}

const (
	turnFailed = iota
	turnEntered
	turnAbandon
	turnWaiting
)

var resumeWait = 5 * time.Second

// turnPlan: everything decided before the turn process starts.
type turnPlan struct {
	c      *conversation
	folder string
	role   string
	id     conversation
	argv   []string
}

// planTurn: the pre-flight of a turn. ok=false with the outcome to return
// when the turn must not start.
func (l *agentDelivery) planTurn(batch []entry) (plan turnPlan, outcome int, ok bool) {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return turnPlan{}, turnAbandon, false
	}
	if a.turnBusy(c) {
		a.mu.Unlock()
		return turnPlan{}, turnWaiting, false
	}
	folder, role := c.Folder, c.Role
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = l.SessionID()
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: pi not found, delivery deferred", l.key)
		a.TurnFailed(l.key, false, "pi not found, delivery deferred")
		return turnPlan{}, turnFailed, false
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		return turnPlan{}, l.turnRefused(c, err), false
	}
	if err := a.approved(mainTree); err != nil {
		a.journal("conversation %s: turn deferred, %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnPlan{}, turnFailed, false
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
		return turnPlan{}, l.turnRefused(c, err), false
	}
	return turnPlan{c: c, folder: folder, role: role, id: id, argv: argv}, 0, true
}

// turnRefused: journals and reports a pre-flight refusal.
func (l *agentDelivery) turnRefused(c *conversation, err error) int {
	l.tool.journal("conversation %s : %v", l.key, err)
	l.tool.TurnFailed(l.key, false, err.Error())
	return turnFailed
}

func (l *agentDelivery) turn(batch []entry) int {
	plan, outcome, ok := l.planTurn(batch)
	if !ok {
		return outcome
	}
	a := l.tool
	sup := identity(&plan.id)
	startedAt := time.Now()
	t, detached, err := a.launchProcess(plan.argv, plan.folder, a.turnEnv(a.confEnv(), plan.role, sup...), turnUnitName(&plan.id))
	if err != nil {
		a.journal("conversation %s: turn failed to start (%v)", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	a.mu.Lock()
	if plan.c.turn != nil || plan.c.Terminated {
		a.mu.Unlock()
		_ = t.Stop()
		abandonFiles(t)
		return turnWaiting
	}
	a.mu.Unlock()
	var ids []string
	for _, e := range batch {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	a.memorize(plan.c, t, detached, false, ids, startedAt)
	defer a.eraseTurn(plan.c, t)
	a.journal("conversation %s: turn started (session %s)", l.key, plan.id.Key)
	return l.reportTurn(plan, t, batch, startedAt)
}

// reportTurn: folds the finished turn's result in and reports it.
func (l *agentDelivery) reportTurn(plan turnPlan, t currentTurn, batch []entry, startedAt time.Time) int {
	a := l.tool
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
		a.journal("conversation %s: turn finished (%s)", l.key, code)
		return turnAbandon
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
			l.key, code, len(batch), contract.JournalCause(err.Error()))
		if !r.RateLimited() {
			a.TurnFailed(l.key, false, err.Error())
		}
		return turnFailed
	}
	a.journal("conversation %s: turn completed (%s, %s)", l.key, code, a.saidReply(c, r.Text))
	a.TurnSucceeded(l.key)
	return turnEntered
}

func (l *agentDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.entered
	l.entered = nil
	return out
}

func (l *agentDelivery) Pulse() (bool, string, bool) {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	finished := c == nil || c.Terminated
	inTurn := !finished && a.turnBusy(c)
	a.mu.Unlock()
	if finished {
		return false, "conversation " + l.key + " ended by Odea", true
	}
	if inTurn {
		return true, "turn in progress", false
	}
	return true, "conversation resumed by connector on each message", false
}

func (l *agentDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

func (l *agentDelivery) Detail() string {
	return "by the machine connector: each message batch is one pi --mode json turn resuming the session (--session-id)"
}

func (l *agentDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

func (l *agentDelivery) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.tool.deliveries.Forget(l.key, l)
	return nil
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
