package dsh

// Turn survival lives in the shared spine (tools/turnspine);
// the names the callers and tests use stay here as thin wrappers.

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the dsh names.
type persistedTurn = turnspine.Persisted

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) concludeTurn(c *conversation) { turnspine.ConcludeTurn(a, c) }

func (a *Agent) alreadyAcked(key, id string) bool { return turnspine.AlreadyAcked(&a.Core, key, id) }

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
