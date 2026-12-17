package pi

// The pi side of the shared spine (tools/turnspine): the process, the output
// files, the survival of turns across restarts and the process tree live
// there once; this file only adapts the Agent and the conversation to the
// spine's hooks.

import (
	"os/exec"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

var _ turnspine.Spine[*conversation] = (*Agent)(nil)
var _ turnspine.Conv = (*conversation)(nil)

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

func (a *Agent) SpineNowISO() string { return nowISO() }

// SpineRenderFirst: the first turn readopted from disk (the session file is
// the durable state, no export directory).
func (a *Agent) SpineRenderFirst(c *conversation, output, errs string, startedAt time.Time, _ string) {
	a.renderFirstTurn(c, output, turnspine.ErrProcessExited, errs, startedAt)
}

func (a *Agent) SpineRenderReadopted(c *conversation, ev *turnspine.Persisted, output, errs string, startedAt time.Time) {
	a.renderReadopted(c, ev, output, errs, startedAt)
}

func (a *Agent) SpineRestartDelivery(key string) {
	if l, ok := a.deliveries.ByKey(key).(*agentDelivery); ok {
		l.restart()
	}
}

// SpineAfterFirst: signal the first turn's end (called with the lock held).
func (a *Agent) SpineAfterFirst(c *conversation) { a.signalFirstDone(c) }

func (c *conversation) SpineKey() string {
	if c.Key != "" {
		return c.Key
	}
	return c.Job
}

func (c *conversation) SpineName() string {
	if c.Job != "" {
		return c.Job
	}
	return c.Key
}

func (c *conversation) SpineTerminated() bool                    { return c.Terminated }
func (c *conversation) SpineTurn() turnspine.Turn                { return c.turn }
func (c *conversation) SetSpineTurn(t turnspine.Turn)            { c.turn = t }
func (c *conversation) SpinePersisted() *turnspine.Persisted     { return c.Persisted }
func (c *conversation) SetSpinePersisted(p *turnspine.Persisted) { c.Persisted = p }
func (c *conversation) SpineAwaitsFirst() bool                   { return c.awaitsFirst }
func (c *conversation) SetSpineAwaitsFirst(v bool)               { c.awaitsFirst = v }

// SpineFirstPending: the session file carries no model yet.
func (c *conversation) SpineFirstPending() bool { return c.TurnModel == "" }

func (c *conversation) SetSpineTurnSince(s string) { c.TurnSince = s }
func (c *conversation) SetSpineTurnEnd(s string)   { c.TurnEnd = s }

// hideWindow: the spine's window-hiding, under the pi name.
func hideWindow(c *exec.Cmd) { turnspine.HideWindow(c) }
