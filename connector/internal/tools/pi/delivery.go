package pi

// The delivery: the queue and its skeleton live in the shared base
// (tools/turnspine); what is tool-only stays here under its names.

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	return turnspine.OpenDelivery(&a.Core, a, s, sig)
}

// DetailText: how pi delivers, one line without secret.
func (a *Agent) DetailText() string {
	if a.relaysTurns() {
		return "by the machine connector: each message batch is one pi --mode rpc turn resuming the session " +
			"(--session-id); a message posted during a turn is steered into it before Pi's next model call"
	}
	return "by the machine connector: each message batch is one pi --mode json turn resuming the session (--session-id)"
}

var (
	_ contract.Tool                    = (*Agent)(nil)
	_ contract.Launches                = (*Agent)(nil)
	_ contract.Terminates              = (*Agent)(nil)
	_ contract.Delivers                = (*Agent)(nil)
	_ contract.ReadsContext            = (*Agent)(nil)
	_ contract.ReadsModel              = (*Agent)(nil)
	_ contract.ReadsTurnState          = (*Agent)(nil)
	_ contract.ReadsActivity           = (*Agent)(nil)
	_ contract.ReadsTokens             = (*Agent)(nil)
	_ contract.ReportsExhaustedPlan    = (*Agent)(nil)
	_ contract.ModelCatalog            = (*Agent)(nil)
	_ contract.AccountProvider         = (*Agent)(nil)
	_ contract.MultiAccountCatalog     = (*Agent)(nil)
	_ contract.TurnsInFlight           = (*Agent)(nil)
	_ contract.ResumesTurns            = (*Agent)(nil)
	_ contract.DeclaredByConnector     = (*Agent)(nil)
	_ contract.WelcomeSheetByConnector = (*Agent)(nil)
	_ contract.TrustByConnector        = (*Agent)(nil)
	_ contract.RepositoryApproval      = (*Agent)(nil)
	_ contract.ApprovalJudge           = (*Agent)(nil)
	_ contract.DeclarationFields       = (*Agent)(nil)
	_ contract.IdentificationHints     = (*Agent)(nil)
	_ contract.ToolGaps                = (*Agent)(nil)
	_ contract.DeliveryProperties      = (*Agent)(nil)
	_ contract.TestedRange             = (*Agent)(nil)
)
