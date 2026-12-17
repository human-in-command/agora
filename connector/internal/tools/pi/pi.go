// Package pi is the adapter of the Pi coding agent
// (`@earendil-works/pi-coding-agent`, the `pi` CLI).
//
// The lifecycle mirrors the other turn-based adapters (vibe, opencode): the
// connector declares the session itself before the first turn under a
// provisional key (the spawn job); a conversation holds a process only for the
// duration of a turn. One turn is one process:
//
//	pi --mode json --no-approve --session-dir <state>/pi-sessions \
//	   --session-id <job> [--model <provider/id>] [--thinking <level>] -- <batch>
//
// The session itself is a JSONL file in the session dir (header
// {"type":"session","version":3,"id":…,"cwd":…}), keyed by `--session-id`, so a
// later turn — or a connector restarted in between — resumes it with the same
// id and working folder. `--mode json` writes one session header then JSONL
// events on stdout (agent_start/turn_start/message_*/tool_execution_*/
// agent_settled/…), diagnostics on stderr; the process exits 0 even when the
// turn failed, the failure is read in the events
// (`message_end.message.stopReason/errorMessage`, `auto_retry_end.finalError`).
//
// Tokens, cost, context fill and model are read from the session file (never
// estimated): cumulative `usage` of the assistant `message` entries and the
// `usage` entries for the totals, the last valid assistant usage's
// `totalTokens` for the context fill (the same formula Pi uses,
// calculateContextTokens), the `model_change` entries for the model.
//
// Guard rails: never outside a git repository, never in the home directory or
// a filesystem root, never outside a root confirmed in Odea, never in a
// repository not approved there, and always `--no-approve` so project-local
// `.pi` resources (extensions are executable code) never load in an unattended
// run. Pi asks no per-tool approval: its enabled built-in tools (read, bash,
// edit, write, …) run directly with the process permissions — that is why
// `agora/session.permission.answer` is declared absent.
package pi

import (
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

const (
	// Tool: the agent_type (the server's `pi` sheet).
	Tool = "pi"
	// Label: the displayed name.
	Label = "Pi"
)

var (
	// VersionRe: a version token from `pi --version` (`1.10.0`).
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// KeyRe: a session key — the provisional spawn job, which is also the
	// Pi `--session-id` (letters, numbers, `.`, `_`, `-` are accepted there).
	KeyRe = regexp.MustCompile(`^pi-[0-9]+-[0-9]+$`)
)

// discardedEnv: variables that must not leak from the connector into a turn
// (Odea's own markers, other tools' markers, stale Pi session markers — Pi
// sets fresh PI_SESSION_* for its own children).
var discardedEnv = []string{
	"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF",
	"ODEA_REPO", "ODEA_ROLE", "ODEA_VIBE_", "PI_CODING_AGENT", "PI_SESSION_ID",
	"PI_SESSION_FILE", "PI_PROVIDER", "PI_MODEL", "PI_REASONING_LEVEL", "AI_AGENT",
}

// agentCandidates: standard user-space install locations of `pi` (the
// installer puts it in ~/.local/bin; npm global and the version managers are
// covered by machine.FindExecutable).
func agentCandidates(goos, home string) []string {
	if home == "" {
		return nil
	}
	if goos == "windows" {
		return []string{filepath.Join(home, ".local", "bin", "pi.exe"),
			filepath.Join(home, "AppData", "Roaming", "npm", "pi.cmd")}
	}
	return []string{filepath.Join(home, ".local", "bin", "pi")}
}

// Gaps: contract.ToolGaps — how Pi's instructions differ from Odea for a
// spawned headless session.
func (*Agent) Gaps() []contract.Gap {
	return []contract.Gap{
		{
			When:        contract.GapLaunched,
			Instruction: "your first message arrives as a user prompt; interactive question tools are disabled",
			Reading: "it comes from Odea, not from a human in front of the screen: " +
				"reach the human with `odea ask`, a thread with `odea write`, then end your turn with \"Done.\"",
		},
	}
}

// OnPlanExhausted: contract.ReportsExhaustedPlan — callback invoked when a
// turn fails on a provider 429 / exhausted quota.
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.mu.Lock()
	a.onPlan = fn
	a.mu.Unlock()
}

// reportRateLimit: reports a 429 / quota exhaustion seen in a turn to Odea at
// once. The provider is the one of the model the turn ran on (fallback: the
// wired account provider).
func (a *Agent) reportRateLimit(r Result) {
	window, resumed, ok := r.QuotaWindow(time.Now())
	if !ok {
		return
	}
	provider := r.Provider
	if provider == "" {
		a.mu.Lock()
		provider = a.accountProvider
		a.mu.Unlock()
	}
	if provider == "" {
		return
	}
	a.mu.Lock()
	cb := a.onPlan
	a.mu.Unlock()
	if cb == nil {
		return
	}
	detail := summary(r.ErrMessage, "429")
	if len(detail) > 120 {
		detail = detail[:120]
	}
	cb(provider, window, resumed, detail)
}

// NextUTCMidnight (pure): next UTC midnight.
func NextUTCMidnight(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// parseVersion (pure): first version-like token in `pi --version` output.
func parseVersion(out string) string {
	for _, f := range strings.Fields(out) {
		if VersionRe.MatchString(f) {
			return f
		}
	}
	return ""
}

// versionOf: `<binary> --version`, the version token.
func versionOf(binary string) string {
	cmd, end := machine.CommandWithTimeout(20*time.Second, binary, "--version")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseVersion(string(out))
}

// firstFile: the first candidate that is a regular file.
func firstFile(candidates []string) string {
	for _, c := range candidates {
		if c != "" && machine.IsRegularFile(c) {
			return c
		}
	}
	return ""
}
