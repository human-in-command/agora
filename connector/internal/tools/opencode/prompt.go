package opencode

// Prompt sizing lives in the shared spine (tools/turnspine/prompt.go); this
// file keeps the opencode names as thin wrappers over the spine's Entry, plus
// the welcome sheet wiring (opencode-only).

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

func maxPrompt(goos string) int { return turnspine.MaxPrompt(goos) }
func promptSize(text, goos string) int {
	return turnspine.PromptSize(text, goos)
}
func promptUnit(goos string) string { return turnspine.PromptUnit(goos) }
func cleanPrompt(text string) string {
	return turnspine.CleanPrompt(text)
}
func resendBrief(t, b int64) string { return turnspine.ResendBrief(t, b) }

// firstPrompt (pure): fits welcome + instruction within the OS prompt limit.
func firstPrompt(welcome string, short func() string, instruction, resend, goos string) (string, string) {
	return turnspine.FirstPrompt(welcome, short, instruction, resend, goos)
}
