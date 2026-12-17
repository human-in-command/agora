package grok

// The delivery: the queue and its skeleton live in the shared base
// (tools/turnspine); what is tool-only stays here under its names.

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// OpenDelivery: contract.Delivers — the shared base, under the grok name.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	return turnspine.OpenDelivery(&a.Core, a, s, sig)
}

// Pulse: ended by Odea (end decided), or without a session to resume after its
// first turn.
func (a *Agent) Pulse(key string) (bool, string, bool) {
	a.Mu.Lock()
	c := a.Convs[key]
	finished := c == nil || c.SpineTerminated()
	inTurn := !finished && turnspine.TurnBusy(&a.Core, c)
	a.Mu.Unlock()
	if finished {
		return false, "conversation " + key + " ended by Odea", true
	}
	if a.conversationOf(c) != "" {
		return true, "conversation resumed by connector on each message", false
	}
	if inTurn {
		return true, "first turn in progress", false
	}
	return false, "launch " + key + ": first turn ended without a Grok session to resume", false
}

// DetailText: how grok delivers, one line without secret.
func (a *Agent) DetailText() string {
	return "by the machine connector: each message batch resumes the conversation (grok --resume)"
}

var (
	_ contract.Tool                 = (*Agent)(nil)
	_ contract.Launches             = (*Agent)(nil)
	_ contract.Terminates           = (*Agent)(nil)
	_ contract.Delivers             = (*Agent)(nil)
	_ contract.ReadsContext         = (*Agent)(nil)
	_ contract.ReadsModel           = (*Agent)(nil)
	_ contract.ReadsTurnState       = (*Agent)(nil)
	_ contract.ReadsActivity        = (*Agent)(nil)
	_ contract.ReadsTokens          = (*Agent)(nil)
	_ contract.ReportsExhaustedPlan = (*Agent)(nil)
	_ contract.ModelCatalog         = (*Agent)(nil)
	_ contract.TurnsInFlight        = (*Agent)(nil)
	_ contract.ResumesTurns         = (*Agent)(nil)
)
