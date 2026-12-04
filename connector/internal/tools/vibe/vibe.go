// Package vibe is the Mistral Vibe CLI adapter (`vibe --prompt`), spawned by
// the connector on the machine owner's Mistral account.
//
// The lifecycle mirrors the other turn-based adapters: the connector declares
// the session itself before the first turn under a provisional key (the spawn
// job); a conversation only holds a process for the duration of a turn;
// delivering messages means resuming the session (`--resume <uuid>`) with the
// batch as the prompt; terminating means killing the turn's process tree and
// refusing further resumes. A turn survives a connector restart (survival.go).
//
// Target interface: Mistral Vibe 3.x (`--output streaming`, `--output-dir`,
// `--model`, `--auto-approve`, `--trust`, `--workdir`, `--resume`), with
// automatic fallback for 2.22.x (where `--output-dir` and `--model` are absent:
// model selection falls back to `VIBE_ACTIVE_MODEL`, and session ID / context /
// token stats are read from `$VIBE_HOME/logs/session/*/meta.json`).
//
// Guard rails: never outside a git repository, never in the home directory or a
// filesystem root, never outside a root confirmed in Agora, and never in a
// repository not approved there.
package vibe

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

const (
	// Tool: the agent_type (the server's `vibe` sheet).
	Tool = "vibe"
	// Provider: the account provider behind Mistral Vibe.
	Provider = "mistral"
)

var (
	// VersionRe: a version token from `vibe --version` (`vibe 2.22.0`, `vibe 3.1.5`).
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// SessionRe: a Vibe session identifier (UUID).
	SessionRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// KeyRe: a session key — the provisional spawn job, or a Vibe session UUID.
	KeyRe = regexp.MustCompile(`^(vibe-[0-9]+-[0-9]+|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$`)
)

// discardedEnv: variables that must not leak from the connector into a turn.
var discardedEnv = []string{
	"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "AGORA_SESSION_", "AGORA_OFF",
	"AGORA_REPO", "AGORA_ROLE", "AGORA_VIBE_",
}

// agentCandidates: standard user-space install locations of `vibe` (uv tool).
func agentCandidates(goos, home string) []string {
	if home == "" {
		return nil
	}
	if goos == "windows" {
		return []string{filepath.Join(home, ".local", "bin", "vibe.exe")}
	}
	return []string{filepath.Join(home, ".local", "bin", "vibe")}
}

// Gaps: contract.ToolGaps — how Mistral Vibe's instructions differ from Agora
// for a spawned headless session.
func (*Agent) Gaps() []contract.Gap {
	return []contract.Gap{
		{
			When:        contract.GapLaunched,
			Instruction: "your first message arrives as a user prompt; interactive question tools are disabled",
			Reading: "it comes from Agora, not from a human in front of the screen: " +
				"reach the human with `agora ask`, a thread with `agora write`, then end your turn with \"Done.\"",
		},
	}
}

// OnPlanExhausted: contract.ReportsExhaustedPlan — callback invoked when a turn
// fails on HTTP 429 or exhausted Mistral quota.
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.mu.Lock()
	a.onPlan = fn
	a.mu.Unlock()
}

// reportRateLimit: reports a 429 or quota exhaustion on Mistral to Agora at once.
func (a *Agent) reportRateLimit(r Result) {
	window, resumed, ok := r.QuotaWindow(time.Now())
	if !ok {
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
	cb(Provider, window, resumed, detail)
}

// NextUTCMidnight (pure): next UTC midnight.
func NextUTCMidnight(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// cliCaps: optional flags supported by the installed `vibe` CLI, detected from
// `vibe --help` (3.x ships `--output-dir`, `--model`, and `--thinking`; 2.22.x
// does not).
type cliCaps struct {
	OutputDir    bool
	ModelFlag    bool
	ThinkingFlag bool
}

// parseVersion (pure): first version-like token in `vibe --version` output
// (handles both `vibe 2.22.0` / `vibe 3.1.5` and bare `3.1.5`).
func parseVersion(out string) string {
	for _, f := range strings.Fields(out) {
		if VersionRe.MatchString(f) {
			return f
		}
	}
	return ""
}

// parseHelpCaps (pure): detects 3.x programmatic flags from `vibe --help`.
func parseHelpCaps(out string) cliCaps {
	return cliCaps{
		OutputDir:    strings.Contains(out, "--output-dir"),
		ModelFlag:    strings.Contains(out, "--model"),
		ThinkingFlag: strings.Contains(out, "--thinking"),
	}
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

// versionCache: cached CLI version and help capabilities, refreshed if the
// binary changes or after one hour.
type versionCache struct {
	binary  string
	modTime time.Time
	readOne time.Time
	version string
	caps    cliCaps
	hasCaps bool
}

func (v *versionCache) read(binary string, readVer func() string, readCaps func() cliCaps) (string, cliCaps) {
	st, err := os.Stat(binary)
	if err != nil {
		return "", cliCaps{}
	}
	if v.binary == binary && v.modTime.Equal(st.ModTime()) && time.Since(v.readOne) < time.Hour && v.hasCaps {
		return v.version, v.caps
	}
	ver := readVer()
	caps := cliCaps{}
	if readCaps != nil {
		caps = readCaps()
	}
	v.binary, v.modTime, v.readOne, v.version, v.caps, v.hasCaps = binary, st.ModTime(), time.Now(), ver, caps, true
	return v.version, v.caps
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

// helpCapsOf: `<binary> --help`, inspected for 3.x flags without connecting.
func helpCapsOf(binary string) cliCaps {
	cmd, end := machine.CommandWithTimeout(20*time.Second, binary, "--help")
	defer end()
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return cliCaps{}
	}
	return parseHelpCaps(string(out))
}

// search: `name` in PATH, "" otherwise.
func search(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}
