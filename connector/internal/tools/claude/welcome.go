package claude

// What Claude Code adds to the declaration body (POST /api/v3/sessions) and the
// environment variables that explicitly designate its session — moved from
// `delivery.DeclarationBody` and `local.Pick`.

import (
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
)

// IdentificationVariables: contract.IdentificationHints.
func (*Claude) IdentificationVariables() []string { return []string{"CLAUDE_CODE_SESSION_ID"} }

// AddFields: contract.DeclarationFields — the pid and the shell (already
// formatted: base name, truncated to 40 runes, without `.exe`); the system
// (os/kernel/arch/wsl/version) is merged in by the caller, which already knows it
// (never while paused: DeclarationBody does not call AddFields for a
// pause).
func (c *Claude) AddFields(sig contract.Signal) contract.ToolFields {
	rawShell := sig.Shell
	shell := filepath.Base(strings.ReplaceAll(rawShell, `\`, "/"))
	if rawShell == "" {
		shell = ""
	}
	if strings.HasSuffix(strings.ToLower(shell), ".exe") {
		shell = shell[:len(shell)-4]
	}
	if shell != "" {
		if r := []rune(shell); len(r) > 40 {
			shell = string(r[:40])
		}
	}
	return contract.ToolFields{PID: sig.PID, Shell: shell}
}
