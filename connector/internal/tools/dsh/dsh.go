// Package dsh is the adapter of DeepSeek Harness (`@deepseek-ai/dsh`, the
// `dsh` CLI).
//
// The lifecycle mirrors the other turn-based adapters (vibe, pi): the
// connector declares the session itself before the first turn under a
// provisional key (the spawn job); a conversation holds a process only for
// the duration of a turn. One turn is one process:
//
//	dsh headless --patch <model.patch.yml> --json --permission-mode workspace-write \
//	   [--session-id <id>] "<task>"
//
// The first turn runs WITHOUT `--session-id` (an unknown id is refused by
// dsh): the session id is read from the first `session` event of the NDJSON
// output and recorded on the conversation; every later turn — or a connector
// restarted in between — resumes with that id. The session is durable at
// startup ($DSH_HOME/sessions/<encoded-cwd>/<id>/ plus a plain-JSON
// projection $DSH_HOME/storages/session_projcache/sessions/<id>.json), so a
// turn killed after its first event resumes as turn 2; killed before it,
// nothing exists on disk and the first turn is GIVEN UP (TurnGaveUp) — a fresh
// session is never started without the brief (RunBatch refuses when no
// session id is known). No orphan in any case: the flock is released on death.
//
// `--json` writes NDJSON run events on stdout (session/status/thinking/text/
// tool_call/tool_result/final), diagnostics on stderr; the process exits 0
// when the task completed, 1 on error (the failure is also in `final`).
//
// Tokens, context fill and model are read from the projection file (never
// estimated): tokenUsage.totals, contextPressure{pressureTokens,
// contextWindow}, modelSelection.lastUsed. A missing reading is declared
// missing (no request counter exists in dsh).
//
// Guard rails: never outside a git repository, never in the home directory or
// a filesystem root, never outside a root confirmed in Odea, never in a
// repository not approved there, always `workspace-write` (the landlock
// sandbox rooted at the repo — reads and the network pass, so `odea` works
// from inside a turn, proven live) with headless approvals failing closed, so
// `agora/session.permission.answer` is declared absent. `DSH_TELEMETRY_MODE`
// is always DISABLED. A Node that is too old makes dsh stop without a word
// (no output, exit 0): the adapter detects it (`dsh --version` prints
// nothing) and refuses the launch with the reason.
package dsh

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

const (
	// Tool: the agent_type (the server's `dsh` sheet).
	Tool = "dsh"
	// Label: the displayed name.
	Label = "DeepSeek Harness"
)

var (
	// VersionRe: a version token from `dsh --version` (`0.3.0-rc.3`).
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// KeyRe: a conversation key — the provisional spawn job (`dsh-<unix>-<n>`).
	KeyRe = regexp.MustCompile(`^dsh-[0-9]+-[0-9]+$`)
	// SessionIDRe: a dsh session id, as its first `session` event carries it
	// (`session-<uuid>`).
	SessionIDRe = regexp.MustCompile(`^session-[0-9A-Za-z._-]{8,64}$`)
)

// discardedEnv: variables that must not leak from the connector into a turn
// (Odea's own markers, other tools' markers, stale dsh markers — the adapter
// sets fresh DSH_HOME / DSH_TELEMETRY_MODE for its own turns).
var discardedEnv = []string{
	"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF",
	"ODEA_REPO", "ODEA_ROLE", "ODEA_VIBE_", "PI_CODING_AGENT", "PI_SESSION_", "AI_AGENT",
	"DSH_",
}

// agentCandidates: standard user-space install locations of `dsh` (the npm
// global bin, the installer's ~/.local/bin; version managers are covered by
// machine.FindExecutable).
func agentCandidates(goos, home string) []string {
	if home == "" {
		return nil
	}
	if goos == "windows" {
		return []string{filepath.Join(home, ".local", "bin", "dsh.exe"),
			filepath.Join(home, "AppData", "Roaming", "npm", "dsh.cmd")}
	}
	return []string{filepath.Join(home, ".local", "bin", "dsh")}
}

// Gaps: contract.ToolGaps — how dsh's instructions differ from Odea for a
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

// parseVersion (pure): the first version-like token in `dsh --version`
// output. Empty when the output carries none — on a Node too old for dsh,
// the command prints NOTHING and exits 0 (the silent no-op the launch guard
// refuses on).
func parseVersion(out string) string {
	for _, f := range strings.Fields(out) {
		if VersionRe.MatchString(f) {
			return f
		}
	}
	return ""
}

// versionOf: `<binary> --version` under `env`, the version token ("" when
// the runtime is too old and dsh stops without a word).
func versionOf(binary string, env []string) string {
	cmd, end := machine.CommandWithTimeout(30*time.Second, binary, "--version")
	defer end()
	cmd.Env = env
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseVersion(string(out))
}

// nodeVersion: the `node` resolved on the PATH of `env`, its `v<major>…`
// token — for the refusal's reason when dsh will not run.
func nodeVersion(env []string) string {
	node := machine.FindExecutable("node")
	if node == "" {
		return ""
	}
	cmd, end := machine.CommandWithTimeout(10*time.Second, node, "--version")
	defer end()
	cmd.Env = env
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// nodeTooOld (pure): a `node --version` token too old for dsh. dsh's engines
// want >= 24.22.3 but runs on >= 22 (verified); below 22 it silently no-ops.
func nodeTooOld(version string) bool {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	return err != nil || n < 22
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
