package dsh

// Turn survival across connector restarts and re-adoption of in-flight turns
// lives in the shared spine (tools/turnspine); this file keeps the dsh names
// the callers and the tests use as thin wrappers, plus the readopted-turn
// fold (in the shared base).
//
// The session itself is dsh's own: the id of the first `session` event,
// resumed with `--session-id` — whatever the connector's fate, a later turn
// resumes it.

import (
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the dsh names.
type persistedTurn = turnspine.Persisted

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) turnBusy(c *conversation) bool { return turnspine.TurnBusy(a, c) }

// TurnsInFlight: contract.TurnsInFlight.
func (a *Agent) TurnsInFlight() []string { return turnspine.TurnsInFlight(a, "dsh") }

// ResumeTurns: contract.ResumesTurns — at the connector's startup, take back
// the turns that survived it.
func (a *Agent) ResumeTurns() { turnspine.ResumeTurns(a) }

func (a *Agent) reconcileTurn(c *conversation) { turnspine.ReconcileTurn(a, c) }

func (a *Agent) concludeTurn(c *conversation) { turnspine.ConcludeTurn(a, c) }

func (a *Agent) turnsRoot() string {
	if a.turnsFolder != "" {
		return a.turnsFolder
	}
	return turnspine.DefaultTurnsRoot("dsh")
}

// renderReadopted: a later turn readopted from disk — the shared base folds
// its result in, under the dsh name.
func (a *Agent) renderReadopted(c *conversation, ev *persistedTurn, output, errs string, startedAt time.Time) {
	turnspine.RenderReadopted(a, c, ev, output, errs, startedAt)
}

func (a *Agent) alreadyAcked(key, id string) bool { return turnspine.AlreadyAcked(a, key, id) }

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
