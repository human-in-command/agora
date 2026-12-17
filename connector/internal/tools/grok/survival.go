package grok

// Turn survival lives in the shared spine (tools/turnspine); the names the
// callers and tests use stay here as thin wrappers. The grok-specific part is
// the resumption source: the Grok session UUID is read from a turn's output,
// or falls back to the UUID fixed at spawn (see conversationOf in agent.go).

import (
	"os"
	"path/filepath"
	"time"

	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the grok names.
type persistedTurn = turnspine.Persisted

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) turnBusy(c *conversation) bool { return turnspine.TurnBusy(&a.Core, c) }

func (a *Agent) reconcileTurn(c *conversation) { turnspine.ReconcileTurn(&a.Core, c) }

func (a *Agent) alive(pid int, start string) bool {
	return turnspine.Alive(a.Machine, pid, start)
}

// renderPersistedResume: the end of a resume turn read back from its file —
// the shared base, under the grok name (the tests use it).
func (a *Agent) renderPersistedResume(c *conversation, ev *persistedTurn, output, errs string) {
	startedAt, _ := time.Parse(time.RFC3339Nano, ev.StartedAt)
	turnspine.RenderReadopted(&a.Core, c, ev, output, errs, startedAt)
}

// renderFirstTurn: folds the first turn in — the shared base, under the name.
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string, startedAt time.Time) {
	turnspine.RenderFirstTurn(&a.Core, c, output, errTurn, errs, startedAt)
}

// writePromptFile writes a turn's prompt to a private 0600 file under the
// turns directory, so `--prompt-file` keeps the prompt off the command line
// (readable by every local user) and out of process listings. The file is
// deleted with the turn's outputs (Persisted.PromptFile), also after a restart.
func (a *Agent) writePromptFile(unit, prompt string) (string, error) {
	d := a.SpineTurnsRoot()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(d, state.Safe(unit)+".prompt")
	if err := os.WriteFile(path, []byte(prompt), 0o600); err != nil {
		return "", err
	}
	return path, nil
}
