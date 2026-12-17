package dsh

// The dsh side of the shared spine (tools/turnspine): the process, the output
// files, the survival of turns across restarts, the process tree and the
// delivery queue live there once; this file only adapts the Agent and the
// conversation to the spine's hooks. Every Conv method is nil-safe: a nil
// conversation answers zero values (the spine carries no nil guards — a typed
// nil in an interface is not nil).

import (
	"os/exec"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/tools/turnspine"
)

var (
	_ turnspine.Spine[*conversation]      = (*Agent)(nil)
	_ turnspine.QueueHooks[*conversation] = (*Agent)(nil)
	_ turnspine.Conv                      = (*conversation)(nil)
	_ contract.Delivery                   = (*turnspine.Queue[*conversation])(nil)
)

func (a *Agent) SpineLock()                      { a.mu.Lock() }
func (a *Agent) SpineUnlock()                    { a.mu.Unlock() }
func (a *Agent) SpineJournal(f string, x ...any) { a.journal(f, x...) }
func (a *Agent) SpineInBackground(fn func())     { a.inBackground(fn) }
func (a *Agent) SpinePersist()                   { a.persist() }
func (a *Agent) SpineGoos() string               { return a.goos }
func (a *Agent) SpineMachine() contract.Machine  { return a.machine }
func (a *Agent) SpineFollowStep() time.Duration  { return a.followStep }
func (a *Agent) SpineTurnsRoot() string          { return a.turnsRoot() }
func (a *Agent) SpineOffService() func(cmd []string, unit string) []string {
	return a.offService
}

// SpineWrap: an npm `.cmd` launcher must go through powershell (wrapCommand).
func (a *Agent) SpineWrap() func(argv []string, env *[]string) []string { return wrapCommand }

func (a *Agent) SpineStart() func(argv []string, folder string, env []string) (turnspine.Turn, error) {
	return a.start
}

func (a *Agent) SpineLaunchFile() func(argv []string, folder string, env []string, output, errs string) (turnspine.Turn, error) {
	return a.launchFile
}

// SpineConvs: call with the lock held.
func (a *Agent) SpineConvs() []*conversation {
	list := make([]*conversation, 0, len(a.convs))
	for _, c := range a.convs {
		list = append(list, c)
	}
	return list
}

// ConvFor: call with the lock held.
func (a *Agent) ConvFor(key string) *conversation { return a.convs[key] }

func (a *Agent) SpineNowISO() string { return nowISO() }

// SpineRenderFirst: the first turn readopted from disk (the dsh session id
// comes from the output's first `session` event — no export directory).
func (a *Agent) SpineRenderFirst(c *conversation, output, errs string, startedAt time.Time, _ string) {
	a.renderFirstTurn(c, output, turnspine.ErrProcessExited, errs, startedAt)
}

func (a *Agent) SpineRenderReadopted(c *conversation, ev *turnspine.Persisted, output, errs string, startedAt time.Time) {
	a.renderReadopted(c, ev, output, errs, startedAt)
}

func (a *Agent) SpineRestartDelivery(key string) {
	if q, ok := a.deliveries.ByKey(key).(*turnspine.Queue[*conversation]); ok {
		q.Restart()
	}
}

// SpineAfterFirst: signal the first turn's end (called with the lock held).
func (a *Agent) SpineAfterFirst(c *conversation) { a.signalFirstDone(c) }

// Deliveries: the registry of the open queues.
func (a *Agent) Deliveries() *deliveries.Deliveries { return &a.deliveries }

// -- the conversation, as the spine sees it (nil-safe) ----------------------

func (c *conversation) SpineKey() string {
	if c == nil {
		return ""
	}
	if c.Key != "" {
		return c.Key
	}
	return c.Job
}

func (c *conversation) SpineName() string {
	if c == nil {
		return ""
	}
	if c.Job != "" {
		return c.Job
	}
	return c.Key
}

func (c *conversation) SpineTerminated() bool {
	return c == nil || c.Terminated
}

func (c *conversation) SpineTurn() turnspine.Turn {
	if c == nil {
		return nil
	}
	return c.turn
}

func (c *conversation) SetSpineTurn(t turnspine.Turn) {
	if c == nil {
		return
	}
	c.turn = t
}

func (c *conversation) SpinePersisted() *turnspine.Persisted {
	if c == nil {
		return nil
	}
	return c.Persisted
}

func (c *conversation) SetSpinePersisted(p *turnspine.Persisted) {
	if c == nil {
		return
	}
	c.Persisted = p
}

func (c *conversation) SpineAwaitsFirst() bool {
	return c != nil && c.awaitsFirst
}

func (c *conversation) SetSpineAwaitsFirst(v bool) {
	if c == nil {
		return
	}
	c.awaitsFirst = v
}

// SpineFirstPending: no dsh session id yet (the first `session` event of the
// readopted first turn has not been read).
func (c *conversation) SpineFirstPending() bool { return c == nil || c.SessionID == "" }

func (c *conversation) SetSpineTurnSince(s string) {
	if c == nil {
		return
	}
	c.TurnSince = s
}

func (c *conversation) SetSpineTurnEnd(s string) {
	if c == nil {
		return
	}
	c.TurnEnd = s
}

func (c *conversation) SpineAcks() []string {
	if c == nil {
		return nil
	}
	return c.ToAcknowledge
}

func (c *conversation) SetSpineAcks(ids []string) {
	if c == nil {
		return
	}
	c.ToAcknowledge = ids
}

// hideWindow: the spine's window-hiding, under the dsh name.
func hideWindow(c *exec.Cmd) { turnspine.HideWindow(c) }
