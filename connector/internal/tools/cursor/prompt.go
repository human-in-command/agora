package cursor

// The prompt limits and batching live in the shared spine (tools/turnspine,
// same wording); this file keeps the cursor names the adapter and tests use,
// plus the welcome sheet.

import (
	"strings"

	"agora/connector/internal/tools/turnspine"
)

// WireWelcomeSheet: contract.WelcomeSheetByConnector.
func (a *Agent) WireWelcomeSheet(read func(sid int64, short bool) (string, error)) {
	a.Mu.Lock()
	a.sheet = read
	a.Mu.Unlock()
}

// shortSheet: the short welcome sheet of the session, "" if it cannot be read
// (logged).
func (a *Agent) shortSheet(sid int64) string {
	a.Mu.Lock()
	read := a.sheet
	a.Mu.Unlock()
	if read == nil || sid <= 0 {
		return ""
	}
	t, err := read(sid, true)
	if err != nil {
		a.journal("session %d: short sheet unreachable (%v)", sid, err)
		return ""
	}
	return strings.TrimSpace(t)
}

func maxPrompt(goos string) int                 { return turnspine.MaxPrompt(goos) }
func promptSize(text, goos string) int          { return turnspine.PromptSize(text, goos) }
func promptUnit(goos string) string             { return turnspine.PromptUnit(goos) }
func resendBrief(thread, briefMsg int64) string { return turnspine.ResendBrief(thread, briefMsg) }
func firstPrompt(welcome string, short func() string, instruction, resend, goos string) (string, string) {
	return turnspine.FirstPrompt(welcome, short, instruction, resend, goos)
}
func batchHeader(name string) string { return turnspine.BatchHeader(name) }
func batchBudget(goos string) int    { return turnspine.BatchBudget(goos) }
func batchThatFits(file []entry, budget int, goos string) (batch, rest []entry, note string) {
	return turnspine.BatchThatFits(file, budget, goos)
}
