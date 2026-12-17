package opencode

// Turn survival lives in the shared spine (tools/turnspine); the names the
// callers and tests use stay here as thin wrappers. The opencode-specific
// part is the resumption source: OpenCode's session (`ses_…`) is read from a
// turn's output, not assumed from the key (see conversationOf in agent.go).

import (
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the opencode names.
type persistedTurn = turnspine.Persisted

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) concludeTurn(c *conversation) { turnspine.ConcludeTurn(a, c) }

func (a *Agent) alreadyAcked(key, id string) bool { return turnspine.AlreadyAcked(&a.Core, key, id) }

func (a *Agent) turnBusy(c *conversation) bool { return turnspine.TurnBusy(&a.Core, c) }

func (a *Agent) reconcileTurn(c *conversation) { turnspine.ReconcileTurn(&a.Core, c) }

func (a *Agent) alive(pid int, start string) bool {
	return turnspine.Alive(a.Machine, pid, start)
}

func (a *Agent) launchProcess(argv []string, folder string, env []string, unit string) (currentTurn, bool, error) {
	return turnspine.LaunchProcess(&a.Core, argv, folder, env, unit)
}

func (a *Agent) memorize(c *conversation, t currentTurn, detached, first bool, messages []string) {
	turnspine.Memorize(&a.Core, c, t, detached, first, messages, "", time.Now())
}

func (a *Agent) eraseTurn(c *conversation, t currentTurn) { turnspine.EraseTurn(&a.Core, c, t) }

func turnUnitName(c *conversation) string { return turnspine.TurnUnitName(Tool, c.SpineName()) }

// renderPersistedResume: the end of a resume turn read back from its file —
// the shared base, under the opencode name (the tests use it).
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
