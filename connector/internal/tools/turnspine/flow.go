package turnspine

// The turn lifecycle and delivery of the shared agent base (base.go): the
// declare and launch of the first turn, the folds of a finished turn (first,
// delivered, readopted) around the single verdict of Classify, the
// termination, and the delivery batch skeleton.

import (
	"errors"
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// -- declare, launch, first turn ------------------------------------------------------------

// DeclareLaunch: retains a fresh conversation for the spawn job, declares it
// to Odea, and records the session id / code on it.
func DeclareLaunch[C BaseConv](b Base[C], job, root string, l contract.Launch, model, thinking string) (C, contract.Declared, error) {
	c := b.NewConv(job, root, l, model, thinking)
	Retain(b, c)
	d, err := b.BaseDeclare()(contract.Signal{
		Tool: b.BaseTool(), Key: job, Cwd: root, Repository: c.SpineRepository(), Role: c.SpineRole(),
		Source: "startup", Action: l.Action,
	})
	if err != nil {
		b.SpineLock()
		delete(b.BaseConvs(), job)
		delete(b.BaseByJob(), job)
		b.SpineUnlock()
		b.SpinePersist()
		var zero C
		return zero, d, err
	}
	b.SpineLock()
	c.SetSpineSID(d.SessionID)
	c.SetSpineCode(d.Code)
	b.SpineUnlock()
	b.SpinePersist()
	b.SpineJournal("spawn %s declared (session %d); %s", job, d.SessionID, d.Wakeup)
	return c, d, nil
}

// Identity: the Odea session identity a turn's process carries.
func Identity[C BaseConv](c C) [][2]string {
	out := [][2]string{{"ODEA_SESSION_ID", fmt.Sprint(c.SpineSID())}}
	if code := c.SpineCode(); code != "" {
		out = append(out, [2]string{"ODEA_SESSION_CODE", code})
	}
	return out
}

// LaunchTurn: starts the first turn of a spawn. On start failure the
// conversation is ended (no turn, will not resume); else the turn is
// memorized (survives a connector restart) and followed in the background.
func LaunchTurn[C BaseConv](b Base[C], c C, argv []string, folder string, env []string) (Turn, error) {
	startedAt := time.Now()
	t, detached, err := LaunchProcess(b, argv, folder, env, TurnUnitName(b.BaseTool(), c.SpineName()))
	if err != nil {
		b.SpineLock()
		c.SetSpineTerminated(true)
		c.SetSpineAwaitsFirst(false)
		b.SpineUnlock()
		b.SpinePersist()
		return nil, contract.NewFailure("%s failed to start: %v", b.BaseTool(), err)
	}
	Memorize(b, c, t, detached, true, nil, "", startedAt)
	b.SpineInBackground(func() { FollowFirstTurn(b, c, t, startedAt) })
	return t, nil
}

// FollowFirstTurn: follows the first turn to its end, then folds it in.
func FollowFirstTurn[C BaseConv](b Base[C], c C, t Turn, startedAt time.Time) {
	output, errTurn := t.Result()
	errs := t.Errors()
	b.SpineLock()
	if c.SpineTurn() == t {
		c.SetSpineTurn(nil)
	}
	finished := c.SpineTerminated()
	b.SpineUnlock()
	defer func() {
		EraseTurn(b, c, t)
		b.SpineLock()
		c.SetSpineAwaitsFirst(false)
		b.SpineAfterFirst(c)
		b.SpineUnlock()
		b.SpineRestartDelivery(c.SpineKey())
	}()
	if finished {
		b.SpineJournal("spawn %s: ended during its first turn (%s)", c.SpineName(), ExitCode(errTurn))
		return
	}
	RenderFirstTurn(b, c, output, errTurn, errs, startedAt)
}

// RenderFirstTurn: folds the first turn in (live or readopted from disk).
// The verdict is Classify's, once for every tool; a failed first turn is
// resumable (TurnFailed, another attempt can come) exactly when the tool's
// durable session exists (Resumable), else given up (TurnGaveUp).
func RenderFirstTurn[C BaseConv](b Base[C], c C, output string, errTurn error, errs string, startedAt time.Time) {
	code := ExitCode(errTurn)
	if errors.Is(errTurn, ErrProcessExited) {
		code = "readopted"
	}
	f := b.CollectFacts(c, output, errs)
	b.SpineLock()
	if f.LastTool != "" {
		c.SetSpineLastTool(f.LastTool)
	}
	b.SpineUnlock()
	done, cause := Classify(f, errTurn)
	if !done {
		ReportQuota(b, f)
		err := WithErrors(fmt.Errorf("%w (%s)", errors.New(cause), code), errs)
		if b.Resumable(c) {
			b.SpineJournal("spawn %s: first turn failed, session resumable: %v",
				c.SpineName(), contract.JournalCause(err.Error()))
			b.BaseTurnFailed(c.SpineKey(), true, err.Error())
		} else {
			b.SpineJournal("spawn %s: first turn failed, no session to resume: %v",
				c.SpineName(), contract.JournalCause(err.Error()))
			b.BaseTurnGaveUp(c.SpineKey(), true, err.Error())
		}
		return
	}
	b.SpineJournal("launch %s: first turn completed (%s, session %s, %s)",
		c.SpineName(), code, f.Session, b.Reply(c, f))
}

// RenderReadopted: folds a later turn readopted from disk in.
func RenderReadopted[C BaseConv](b Base[C], c C, ev *Persisted, output, errs string, startedAt time.Time) {
	f := b.CollectFacts(c, output, errs)
	b.SpineLock()
	if f.LastTool != "" {
		c.SetSpineLastTool(f.LastTool)
	}
	b.SpineUnlock()
	b.SpinePersist()
	done, cause := Classify(f, ErrProcessExited)
	if !done {
		ReportQuota(b, f)
		err := WithErrors(fmt.Errorf("%w (readopted)", errors.New(cause)), errs)
		b.SpineJournal("conversation %s: readopted turn failed, %d message(s) to retry: %v",
			c.SpineName(), len(ev.Messages), contract.JournalCause(err.Error()))
		if !f.RateLimited {
			b.BaseTurnFailed(c.SpineKey(), false, err.Error())
		}
		return
	}
	b.SpineJournal("conversation %s: readopted turn completed (%s)", c.SpineName(), b.Reply(c, f))
	Acknowledge(b, c.SpineKey(), ev.Messages)
}

// Done: the turn process has finished.
func Done(t Turn) bool {
	select {
	case <-t.Finished():
		return true
	default:
		return false
	}
}

// Terminate: contract.Terminates — the shared body.
func Terminate[C BaseConv](b Base[C], launched map[string]any) (string, error) {
	job, _ := launched["job"].(string)
	key, _ := launched["session_key"].(string)
	b.SpineLock()
	c := b.BaseByJob()[job]
	if c.SpineKey() == "" && key != "" {
		c = b.ConvFor(key)
	}
	if c.SpineKey() == "" {
		b.SpineUnlock()
		if b.BaseKeyRe().MatchString(key) {
			Retain(b, b.NewEnded(key))
			return "conversation " + key + ": no turn in progress, will not resume", nil
		}
		return "", contract.NewRefusal("spawn %s unknown to this connector", pyjson.Str(launched["job"]))
	}
	name := c.SpineKey()
	if c.SpineTerminated() {
		b.SpineUnlock()
		return "conversation " + name + ": already ended, nothing to stop", nil
	}
	c.SetSpineTerminated(true)
	t := c.SpineTurn()
	ev := c.SpinePersisted()
	b.SpineUnlock()
	b.SpinePersist()
	if t != nil && !Done(t) && t.Active() {
		if err := t.Stop(); err != nil {
			return "", contract.NewFailure("cannot stop turn for %s: %v", name, err)
		}
		EraseTurn(b, c, t)
		return "conversation " + name + ": running turn stopped (process tree), will not resume", nil
	}
	if ev != nil && Alive(b.SpineMachine(), ev.PID, ev.Start) {
		if err := StopPid(ev.PID); err != nil {
			return "", contract.NewFailure("cannot stop turn for %s: %v", name, err)
		}
		ConcludeTurn(b, c)
		return "conversation " + name + ": running turn stopped (process tree), will not resume", nil
	}
	ConcludeTurn(b, c)
	return "conversation " + name + ": turn already finished, no process to stop; will not resume", nil
}

// -- delivery -------------------------------------------------------------------------------

// OpenDelivery: contract.Delivers — opens the shared queue of a conversation.
func OpenDelivery[C BaseConv](b Base[C], tool string, s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	b.SpineLock()
	c := b.ConvFor(s.Key)
	b.SpineUnlock()
	if c.SpineKey() == "" || c.SpineTerminated() {
		return nil, contract.NewRefusal("%s conversation unknown or ended", tool)
	}
	q := NewQueue[C](b, s.Key)
	if sig.WithSessionID {
		q.SetSID(sig.SessionID)
	} else if s.WithSessionID {
		q.SetSID(s.SessionID)
	}
	g := b.Deliveries().Keep(s.Key, q)
	if qq, ok := g.(*Queue[C]); ok {
		qq.ResumeAcks()
	}
	return g, nil
}

// PreTurn: the shared pre-flight of a batch turn — the conversation exists,
// is not terminated, and has no turn in flight. On ok=false, outcome is the
// queue's answer.
func PreTurn[C BaseConv](b Base[C], key string) (C, bool, int) {
	b.SpineLock()
	c := b.ConvFor(key)
	if c.SpineTerminated() {
		b.SpineUnlock()
		return c, false, TurnAbandon
	}
	if TurnBusy(b, c) {
		b.SpineUnlock()
		return c, false, TurnWaiting
	}
	b.SpineUnlock()
	return c, true, 0
}

// TurnRefused: journals and reports a pre-flight refusal.
func TurnRefused[C BaseConv](b Base[C], key string, err error) int {
	b.SpineJournal("conversation %s : %v", key, err)
	b.BaseTurnFailed(key, false, err.Error())
	return TurnFailed
}

// RunBatch: one batch as one turn — the shared skeleton: the adapter's
// pre-flight (PrepareTurn), the launch, the busy re-check, the memorized
// turn, the fold (ReportTurn). Returns one of the Turn* queue outcomes.
func RunBatch[C BaseConv](b Base[C], key string, batch []Entry) int {
	prep, outcome, ok := b.PrepareTurn(key, batch)
	if !ok {
		return outcome
	}
	startedAt := time.Now()
	t, detached, err := LaunchProcess(b, prep.Argv, prep.Folder, prep.Env,
		TurnUnitName(b.BaseTool(), prep.Conv.SpineName()))
	if err != nil {
		b.SpineJournal("conversation %s: turn failed to start (%v)", key, err)
		b.BaseTurnFailed(key, false, err.Error())
		return TurnFailed
	}
	b.SpineLock()
	c := prep.Conv
	if c.SpineTurn() != nil || c.SpineTerminated() {
		b.SpineUnlock()
		_ = t.Stop()
		AbandonFiles(t, "")
		return TurnWaiting
	}
	b.SpineUnlock()
	var ids []string
	for _, e := range batch {
		if e.ID != "" {
			ids = append(ids, e.ID)
		}
	}
	Memorize(b, c, t, detached, false, ids, "", startedAt)
	defer EraseTurn(b, c, t)
	b.SpineJournal("conversation %s: turn started (session %s)", key, c.SpineName())
	return ReportTurn(b, prep, t, batch, startedAt)
}

// ReportTurn: folds a finished batch turn in and reports the queue outcome.
func ReportTurn[C BaseConv](b Base[C], prep TurnPrep[C], t Turn, batch []Entry, startedAt time.Time) int {
	c := prep.Conv
	output, errTurn := t.Result()
	code := ExitCode(errTurn)
	b.SpineLock()
	if c.SpineTurn() == t {
		c.SetSpineTurn(nil)
	}
	finished := c.SpineTerminated()
	b.SpineUnlock()
	if finished {
		b.SpineJournal("conversation %s: turn finished (%s)", c.SpineName(), code)
		return TurnAbandon
	}
	errs := t.Errors()
	f := b.CollectFacts(c, output, errs)
	b.SpineLock()
	if f.LastTool != "" {
		c.SetSpineLastTool(f.LastTool)
	}
	b.SpineUnlock()
	b.SpinePersist()
	done, cause := Classify(f, errTurn)
	if !done {
		ReportQuota(b, f)
		err := WithErrors(fmt.Errorf("%w (%s)", errors.New(cause), code), errs)
		b.SpineJournal("conversation %s: turn failed (%s), %d message(s) requeued: %v",
			c.SpineName(), code, len(batch), contract.JournalCause(err.Error()))
		if !f.RateLimited {
			b.BaseTurnFailed(c.SpineKey(), false, err.Error())
		}
		return TurnFailed
	}
	b.SpineJournal("conversation %s: turn completed (%s, %s)", c.SpineName(), code, b.Reply(c, f))
	b.BaseTurnSucceeded(c.SpineKey())
	return TurnEntered
}

// DeliveriesSID: the session number the open queue holds for this key.
func DeliveriesSID[C BaseConv](b Base[C], key string) int64 {
	if q, ok := b.Deliveries().ByKey(key).(*Queue[C]); ok {
		return q.SessionID()
	}
	return 0
}

// Pulse: the queue's liveness, the shared wording.
func Pulse[C BaseConv](b Base[C], key string) (bool, string, bool) {
	b.SpineLock()
	c := b.ConvFor(key)
	finished := c.SpineTerminated()
	inTurn := !finished && TurnBusy(b, c)
	b.SpineUnlock()
	if finished {
		return false, "conversation " + key + " ended by Odea", true
	}
	if inTurn {
		return true, "turn in progress", false
	}
	return true, "conversation resumed by connector on each message", false
}

// ReportQuota: reports a rate-limited turn to Odea at once (the quota
// window). The provider is the one of the model the turn ran on (fallback:
// the wired account provider).
func ReportQuota[C BaseConv](b Base[C], f Facts) {
	window, resumed, ok := QuotaWindow(f.RateLimited, f.ErrMessage, time.Now())
	if !ok {
		return
	}
	provider := f.Provider
	if provider == "" {
		provider = b.BaseAccountProvider()
	}
	if provider == "" {
		return
	}
	cb := b.BaseOnPlan()
	if cb == nil {
		return
	}
	detail := Summary(f.ErrMessage, "429")
	if len(detail) > 120 {
		detail = detail[:120]
	}
	cb(provider, window, resumed, detail)
}
