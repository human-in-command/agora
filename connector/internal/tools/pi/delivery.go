package pi

// The pi delivery: the batch queue, its skeleton (RunBatch) and the folds
// live in the shared base (tools/turnspine); this file holds what is pi-only
// — opening the queue, the prompt-size batching over the queue's entries,
// and the liveness pulse — under the pi names.

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// -- delivery ----------------------------------------------------------------------------------

// OpenDelivery: contract.Delivers.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	return turnspine.OpenDelivery(a, Tool, s, sig)
}

func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

// FitBatch: the prompt-size batching (shared, over the queue's entries).
func (a *Agent) FitBatch(file []turnspine.Entry) ([]turnspine.Entry, []turnspine.Entry, string) {
	return turnspine.BatchThatFits(file, turnspine.BatchBudget(a.goos), a.goos)
}

// RunBatch: one batch as a `pi --mode json --session-id <job>` turn — the
// shared skeleton (tools/turnspine.RunBatch), under the pi name. Returns a
// turnspine.Turn* outcome for the shared queue.
func (a *Agent) RunBatch(key string, batch []turnspine.Entry) int {
	return turnspine.RunBatch(a, key, batch)
}

// Pulse: the queue's liveness, pi's terms.
func (a *Agent) Pulse(key string) (bool, string, bool) {
	return turnspine.Pulse(a, key)
}

// DetailText: how pi delivers, one line without secret.
func (a *Agent) DetailText() string {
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
