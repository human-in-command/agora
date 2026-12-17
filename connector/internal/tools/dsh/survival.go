package dsh

// Turn survival across connector restarts and re-adoption of in-flight turns
// lives in the shared spine (tools/turnspine); this file keeps the dsh names
// as thin wrappers, plus what is dsh-only (the readopted-turn fold, the
// message acknowledgements).
//
// The session itself is dsh's own: the id of the first `session` event,
// resumed with `--session-id` — whatever the connector's fate, a later turn
// resumes it.

import (
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the dsh names.
type persistedTurn = turnspine.Persisted
type tailOfTurn = turnspine.Tail

const (
	turnMissing = turnspine.TurnMissing
	followTurn  = turnspine.FollowTurn
	readTurn    = turnspine.ReadTurn
)

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) tailOf(ev *persistedTurn) tailOfTurn { return turnspine.TailOf(a.machine, ev) }

func (a *Agent) alive(pid int, start string) bool { return turnspine.Alive(a.machine, pid, start) }

func (a *Agent) turnBusy(c *conversation) bool { return turnspine.TurnBusy(a, c) }

func (a *Agent) wouldBeCut(c *conversation) bool { return turnspine.WouldBeCut(a, c) }

// TurnsInFlight: contract.TurnsInFlight.
func (a *Agent) TurnsInFlight() []string { return turnspine.TurnsInFlight(a, "dsh") }

// ResumeTurns: contract.ResumesTurns — at the connector's startup, take back
// the turns that survived it.
func (a *Agent) ResumeTurns() { turnspine.ResumeTurns(a) }

func (a *Agent) reconcileTurn(c *conversation) { turnspine.ReconcileTurn(a, c) }

func (a *Agent) concludeTurn(c *conversation) { turnspine.ConcludeTurn(a, c) }

func (a *Agent) launchProcess(argv []string, folder string, env []string, unit string) (currentTurn, bool, error) {
	return turnspine.LaunchProcess(a, argv, folder, env, unit)
}

func (a *Agent) turnsRoot() string {
	if a.turnsFolder != "" {
		return a.turnsFolder
	}
	return turnspine.DefaultTurnsRoot("dsh")
}

func (a *Agent) memorize(c *conversation, t currentTurn, detached, first bool, messages []string, startedAt time.Time) {
	turnspine.Memorize(a, c, t, detached, first, messages, "", startedAt)
}

func (a *Agent) eraseTurn(c *conversation, t currentTurn) { turnspine.EraseTurn(a, c, t) }

func abandonFiles(t currentTurn) { turnspine.AbandonFiles(t, "") }

func turnUnitName(c *conversation) string {
	name := c.Job
	if name == "" {
		name = c.Key
	}
	return turnspine.TurnUnitName("dsh", name)
}

// stopPid: the spine's tree kill, under the dsh name.
func stopPid(pid int) error { return turnspine.StopPid(pid) }

// renderReadopted: a later turn readopted from disk — fold its result in.
func (a *Agent) renderReadopted(c *conversation, ev *persistedTurn, output, errs string, startedAt time.Time) {
	r := a.collectResult(c, output, errs, errProcessExited, startedAt)
	a.mu.Lock()
	if r.LastTool != "" {
		c.LastTool = r.LastTool
	}
	if r.LastPhase != "" {
		c.LastPhase = r.LastPhase
	}
	a.mu.Unlock()
	a.persist()
	name := c.Key
	if name == "" {
		name = c.Job
	}
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%w (readopted)", err), errs)
		a.journal("conversation %s: readopted turn failed, %d message(s) to retry: %v",
			name, len(ev.Messages), contract.JournalCause(err.Error()))
		if !r.RateLimited() {
			a.TurnFailed(c.Key, false, err.Error())
		}
		return
	}
	a.journal("conversation %s: readopted turn completed (%s)", name, a.saidReply(c, r.Text))
	a.acknowledgeMessages(c, ev.Messages)
}

// -- message acknowledgements: in the shared spine (turnspine) ------------

func (a *Agent) acknowledgeMessages(c *conversation, ids []string) {
	turnspine.Acknowledge(a, c.SpineKey(), ids)
}

func (a *Agent) alreadyAcked(key, id string) bool { return turnspine.AlreadyAcked(a, key, id) }

func (a *Agent) removeAck(key, id string) { turnspine.RemoveAck(a, key, id) }

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
