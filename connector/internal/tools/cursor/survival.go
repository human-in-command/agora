package cursor

// Turn survival lives in the shared spine (tools/turnspine); the names the
// callers and tests use stay here as thin wrappers. The cursor-specific part
// is the resumption source: the session_id comes from the attached
// conversation, the key of older sessions, or the sessionStart attachment
// (see conversationOf in agent.go).

import (
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the cursor names.
type persistedTurn = turnspine.Persisted

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) turnBusy(c *conversation) bool { return turnspine.TurnBusy(&a.Core, c) }

func (a *Agent) reconcileTurn(c *conversation) { turnspine.ReconcileTurn(&a.Core, c) }

func (a *Agent) alive(pid int, start string) bool {
	return turnspine.Alive(a.Machine, pid, start)
}

// TurnsInFlight: contract.TurnsInFlight — the shared base, under the cursor name.
func (a *Agent) TurnsInFlight() []string {
	return turnspine.TurnsInFlight(&a.Core, AgentTool)
}

// ResumeTurns: contract.ResumesTurns — the turns persisted at startup, taken
// back by the shared base.
func (a *Agent) ResumeTurns() { turnspine.ResumeTurns(&a.Core) }

// renderPersistedResume: the end of a resume turn read back from its file —
// the shared base, under the cursor name (the tests use it).
func (a *Agent) renderPersistedResume(c *conversation, ev *persistedTurn, output, errs string) {
	startedAt, _ := time.Parse(time.RFC3339Nano, ev.StartedAt)
	turnspine.RenderReadopted(&a.Core, c, ev, output, errs, startedAt)
}

// renderFirstTurn: folds the first turn in — the shared base, under the name.
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string, startedAt time.Time) {
	turnspine.RenderFirstTurn(&a.Core, c, output, errTurn, errs, startedAt)
}

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
