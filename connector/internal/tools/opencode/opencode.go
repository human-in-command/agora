// Package opencode is the OpenCode adapter (`opencode run`), spawned by the
// connector on the machine owner's OpenRouter key capped at $0.
//
// The shape is the shared turn-agent base (tools/turnspine): the connector
// declares the session itself before the first turn, under a provisional key
// (the spawn job); a conversation only has a process for the duration of a
// turn; delivering to it means resuming it (`--session <ses_…>`) with the
// messages as the prompt; ending it means killing the tree of its turn and
// never resuming it again. A turn survives a restart of the connector.
//
// What OpenCode gives: its session identifier on every JSON event, the tokens of
// each model call (`step_finish`), whose last total is the fill level of the
// context — Odea's automatic handoff reads it against the model's window — and
// the provider's refusals as `error` events, a 429 among them, reported at once
// to Odea (OnPlanExhausted).
//
// Guard rails: never outside a git repository, nor in the home directory; never
// outside a root confirmed in Odea, nor in a repository that is not ticked
// there (the shared base's ChosenRepo/Approved). And the zero-cost rule
// (models.go): only the free OpenRouter models, `:free` or the router.
package opencode

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/tools/turnspine"
)

// Tool: the agent_type (the server's `opencode` sheet).
const Tool = "opencode"

var (
	// VersionRe: a version as `opencode --version` returns it (`1.19.6`).
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// SessionRe: an OpenCode session identifier (`ses_ddb8e0868ffeBclhD2W7x4zASZ`).
	SessionRe = regexp.MustCompile(`^ses_[A-Za-z0-9]{8,60}$`)
	// KeyRe: a session key — the spawn job, or an OpenCode session.
	KeyRe = regexp.MustCompile(`^(opencode-[0-9]+-[0-9]+|ses_[A-Za-z0-9]{8,60})$`)
)

// discardedEnv: what must not leak from the connector into a turn (another Odea
// identity, another tool's session, our own variables).
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF",
	"ODEA_REPO", "ODEA_ROLE", "ODEA_OPENCODE_", "OPENCODE_SERVER_"}

// agentCandidates: where OpenCode is installed in user space
// (`~/.local/bin/opencode`, `~/.opencode/bin/opencode` for the official script).
func agentCandidates(goos, home string) []string {
	if home == "" {
		return nil
	}
	if goos == "windows" {
		return []string{filepath.Join(home, ".opencode", "bin", "opencode.exe")}
	}
	return []string{filepath.Join(home, ".local", "bin", "opencode"), filepath.Join(home, ".opencode", "bin", "opencode")}
}

// Gaps: contract.ToolGaps — what OpenCode says differently from Odea for a
// spawned session: welcome sheet, rules and brief reach it as a user's message,
// nobody reads its screen, and its `question` tool waits for an answer nobody
// gives.
func (*Agent) Gaps() []contract.Gap {
	return []contract.Gap{
		{When: contract.GapLaunched,
			Instruction: "your first message arrives as a user message; `question` tool",
			Reading: "it comes from Odea, not from a human in front of the screen: nobody reads `question`; " +
				"reach the human with `odea ask`, a thread with `odea write`, then end your turn with \"Done.\""},
	}
}

// OnPlanExhausted: contract.ReportsExhaustedPlan — the callback called on a
// provider's 429.
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.Mu.Lock()
	a.OnPlan = fn
	a.Mu.Unlock()
}

// reportRateLimit: a turn refused for quota or credit goes to Odea at once.
func (a *Agent) reportRateLimit(r Result) { a.reportRateLimitFor(nil, r) }

// reportRateLimitFor: a turn refused for quota or credit goes to Odea at once
// (the declared QuotaReport of the base). A refusal that only says one model
// is busy upstream ("temporarily rate-limited upstream", overloaded) or a
// transient 502/503 is not an account quota pause: the batch waits and is
// retried, nothing is reported as out-of-credit.
func (a *Agent) reportRateLimitFor(c *conversation, r Result) {
	a.Mu.Lock()
	cb := a.OnPlan
	a.Mu.Unlock()
	provider, window, resumed, detail, ok := quotaReport(c, r.RateLimited(), r.ErrMessage, time.Now())
	if !ok || cb == nil {
		return
	}
	cb(provider, window, resumed, detail)
}

// quotaReport (pure): the (provider, window, resumed, detail) of a quota
// refusal, or ok=false when it is not one (a busy upstream, a transient).
func quotaReport(c *conversation, rateLimited bool, errMessage string, now time.Time) (provider, window string, resumed time.Time, detail string, ok bool) {
	if !rateLimited {
		return "", "", time.Time{}, "", false
	}
	s := strings.ToLower(errMessage)
	if isBusyModel(s) || !planExhausted(s) {
		return "", "", time.Time{}, "", false
	}
	switch {
	case strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily"):
		window, resumed = "jour", NextUTCMidnight(now)
	case strings.Contains(s, "month") || strings.Contains(s, "budget") || strings.Contains(s, "credit") ||
		strings.Contains(s, "billing") || strings.Contains(s, "balance") || strings.Contains(s, "insufficient") ||
		strings.Contains(s, "key limit") || strings.Contains(s, "spending limit"):
		window = "cycle"
	default:
		window = "5h"
	}
	provider = FreeProvider
	if c != nil {
		if p := strings.TrimSpace(c.SpineProvider()); p != "" {
			provider = p
		} else if p, _, hasSlash := strings.Cut(strings.TrimSpace(c.Model), "/"); hasSlash && p != "" {
			provider = p
		}
	}
	detail = turnspine.Summary(errMessage, "429")
	if len(detail) > 120 {
		detail = detail[:120]
	}
	return provider, window, resumed, detail, true
}

// NextUTCMidnight (pure): when OpenRouter's daily free quota comes back.
func NextUTCMidnight(now time.Time) time.Time { return turnspine.NextUTCMidnight(now) }

// firstFile: the first candidate that is a file.
func firstFile(candidates []string) string { return turnspine.FirstFile(candidates) }

// versionCache: the version read from a binary, kept as long as the binary does
// not change (one hour at most).
type versionCache struct {
	binary  string
	modTime time.Time
	readOne time.Time
	version string
}

func (v *versionCache) read(binary string, read func() string) string {
	st, err := os.Stat(binary)
	if err != nil {
		return ""
	}
	if v.binary == binary && v.modTime.Equal(st.ModTime()) && time.Since(v.readOne) < time.Hour {
		return v.version
	}
	v.binary, v.modTime, v.readOne, v.version = binary, st.ModTime(), time.Now(), read()
	return v.version
}

// versionOf: `<binary> --version`, the first word if it is a version.
func versionOf(binary string) string {
	cmd, end := machine.CommandWithTimeout(20*time.Second, binary, "--version")
	defer end()
	turnspine.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	if l := strings.Fields(string(out)); len(l) > 0 && VersionRe.MatchString(l[0]) {
		return l[0]
	}
	return ""
}
