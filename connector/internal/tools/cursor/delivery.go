package cursor

// The delivery: the queue and its skeleton live in the shared base
// (tools/turnspine); what is cursor-only stays here under its names. The
// IDE's own delivery (ide.go, mailbox.go) is untouched, opened by the IDE
// adapter — not by this one.

import (
	"os"
	"path/filepath"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/tools/turnspine"
)

// entry: one queued message, in the cursor prompt batching's terms.
type entry = turnspine.Entry

// OpenDelivery: contract.Delivers — the shared base, under the cursor name.
func (a *Agent) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	return turnspine.OpenDelivery(&a.Core, a, s, sig)
}

// FitBatch: the prompt-size batching of the queued entries.
func (a *Agent) FitBatch(file []entry) (batch, waits []entry, note string) {
	return batchThatFits(file, batchBudget(a.Goos), a.Goos)
}

// RunBatch: one resume turn per batch — the shared base, under the cursor name.
func (a *Agent) RunBatch(key string, batch []entry) turnspine.BatchResult {
	return turnspine.RunBatch(&a.Core, key, batch)
}

// Pulse: ended by Odea (end decided), or gone from `~/.cursor/chats`.
func (a *Agent) Pulse(key string) (bool, string, bool) {
	a.Mu.Lock()
	c := a.Convs[key]
	finished := c == nil || c.SpineTerminated()
	inTurn := !finished && turnspine.TurnBusy(&a.Core, c)
	a.Mu.Unlock()
	if finished {
		return false, "conversation " + key + " ended by Odea", true
	}
	conv := a.conversationOf(c)
	if conv == "" {
		if inTurn {
			return true, "first turn in progress", false
		}
		return false, "spawn " + key + ": first turn ended without a Cursor conversation to resume", false
	}
	chats := filepath.Join(a.cursorFolder, "chats")
	e, err := os.ReadDir(chats)
	if err != nil {
		return true, "~/.cursor/chats unreadable: conversation assumed alive", false
	}
	for _, x := range e {
		if x.IsDir() && machine.IsDir(filepath.Join(chats, x.Name(), conv)) {
			return true, "conversation resumed by connector on each message", false
		}
	}
	if inTurn {
		return true, "first turn in progress", false
	}
	return false, "conversation " + conv + " missing from ~/.cursor/chats", false
}

// DetailText: how the CLI delivers, one line without secret.
func (a *Agent) DetailText() string {
	return "by the machine connector: during a turn, between two tools (postToolUse hook); " +
		"otherwise each message batch resumes the conversation (cursor-agent -p --resume)"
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
