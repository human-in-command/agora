// Package grok is the Grok Build adapter (`grok -p … --output-format streaming-json`),
// spawned by the connector on the machine owner's xAI account.
//
// The lifecycle mirrors the opencode adapter: the connector declares the session
// before its first turn under a provisional key (the spawn job) and assigns a
// fresh UUID via `-s <uuid>`; a conversation only has a process for the duration
// of a turn; delivering messages resumes it (`--resume <uuid>`); ending it kills
// the active turn's process tree and blocks further resumes. A turn survives a
// connector restart (survival.go).
//
// Privacy hardening: every turn runs with `--always-approve` and
// `--no-subagents`, after verifying read-only that `config.toml` locks down
// telemetry, trace upload, auto-update, workspace teleport, and error
// reporting. Every turn also enforces the matching privacy environment
// variables verified against the binary while stripping external OTEL,
// trace-upload, and inline config overlay variables.
//
// Guard rails: never outside a git repository, never in the home directory or a
// filesystem root, never outside a root confirmed in Agora, and never in a
// repository not approved there.
package grok

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// Tool: the agent_type (matches the server's `grok` tool sheet).
const Tool = "grok"

// Provider: the subscription provider behind Grok Build.
const Provider = "xai"

var (
	// VersionRe: a semantic version as returned by `grok --version`.
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// SessionRe: a UUID passed to `-s` / `--resume`.
	SessionRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// KeyRe: an Agora session key — the spawn job, or a Grok session UUID.
	KeyRe = regexp.MustCompile(`^(grok-[0-9]+-[0-9]+|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$`)
)

// discardedEnv: variables that must not leak from the connector into a turn
// (another Agora identity, another tool's session, external telemetry, trace
// upload endpoints, or inline config overlays that could bypass config.toml).
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "AGORA_SESSION_", "AGORA_OFF",
	"AGORA_REPO", "AGORA_ROLE", "AGORA_GROK_", "GROK_EXTERNAL_OTEL", "GROK_INTERNAL_OTLP_",
	"GROK_TRACE_UPLOAD_", "GROK_CONFIG"}

// hardenedEnv: privacy and safety overrides verified in the `grok` binary and
// forced on every turn so telemetry, trace/workspace uploads, error reporting,
// auto-updates, and child subagents stay off.
var hardenedEnv = [][2]string{
	{"GROK_TELEMETRY_ENABLED", "0"},
	{"DISABLE_TELEMETRY", "1"},
	{"GROK_TELEMETRY_TRACE_UPLOAD", "0"},
	{"GROK_TELEMETRY_MIXPANEL_ENABLED", "0"},
	{"GROK_DISABLE_AUTOUPDATER", "1"},
	{"GROK_AUTO_UPDATE", "0"},
	{"GROK_ERROR_REPORTING", "0"},
	{"GROK_SUBAGENTS", "0"},
	{"GROK_WORKSPACE_DATA_COLLECTION_DISABLED", "1"},
	{"GROK_WORKSPACE_UPLOAD_QUEUE_ENABLED", "0"},
}

// agentCandidates: user-space install locations for the `grok` binary.
// Checks `~/.grok/` first because manual installs keep `grok` there rather
// than in PATH.
func agentCandidates(goos, home string) []string {
	if home == "" {
		return nil
	}
	if goos == "windows" {
		return []string{
			filepath.Join(home, ".grok", "bin", "grok.exe"),
			filepath.Join(home, ".grok", "grok.exe"),
			filepath.Join(home, ".local", "bin", "grok.exe"),
			filepath.Join(home, ".cargo", "bin", "grok.exe"),
		}
	}
	return []string{
		filepath.Join(home, ".grok", "bin", "grok"),
		filepath.Join(home, ".grok", "grok"),
		filepath.Join(home, ".local", "bin", "grok"),
		filepath.Join(home, ".cargo", "bin", "grok"),
	}
}

// Gaps: contract.ToolGaps — explains to a spawned Grok Build session how Agora
// reaches it and how to reply when no human watches the terminal.
func (*Agent) Gaps() []contract.Gap {
	return []contract.Gap{
		{When: contract.GapLaunched,
			Instruction: "your first message arrives as a user message; no human watches the terminal",
			Reading: "it comes from Agora, not from a human in front of the screen: " +
				"reach the human with `agora ask`, a thread with `agora write`, then end your turn with \"Done.\""},
	}
}

// OnPlanExhausted: contract.ReportsExhaustedPlan — plugs in the callback
// invoked on an xAI 429 or exhausted quota refusal.
func (a *Agent) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	a.mu.Lock()
	a.onPlan = fn
	a.mu.Unlock()
}

// reportRateLimit notifies Agora immediately when a turn fails because the xAI
// account's quota is exhausted (not a transient upstream/per-minute burst).
func (a *Agent) reportRateLimit(r Result, errs string) {
	window, detail, exhausted := QuotaExhaustion(r, errs)
	if !exhausted {
		return
	}
	a.mu.Lock()
	cb := a.onPlan
	a.mu.Unlock()
	if cb == nil {
		return
	}
	detail = summary(detail, "429")
	if len(detail) > 120 {
		detail = detail[:120]
	}
	cb(Provider, window, time.Time{}, detail)
}

// newSessionUUID generates a random RFC 4122 UUIDv4 string for `-s <uuid>`.
func newSessionUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Fallback to timestamp-derived bytes only if the OS entropy source fails.
		now := uint64(time.Now().UnixNano())
		for i := 0; i < 8; i++ {
			b[i] = byte(now >> (8 * i))
			b[8+i] = byte(now >> (8 * (7 - i)))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// firstFile: the first candidate that exists as a regular file.
func firstFile(candidates []string) string {
	for _, c := range candidates {
		if c != "" && machine.IsRegularFile(c) {
			return c
		}
	}
	return ""
}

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

// ParseVersion (pure): extracts the semantic version from `grok --version`
// output (e.g. "grok 0.2.93", "grok-build v0.2.93", or "0.2.93").
func ParseVersion(output string) string {
	firstLine, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	for _, tok := range strings.Fields(firstLine) {
		cand := strings.TrimPrefix(tok, "v")
		if VersionRe.MatchString(cand) {
			return cand
		}
	}
	return ""
}

// versionOf: `<binary> --version`, parsed without contacting any server.
func versionOf(binary string) string {
	cmd, end := machine.CommandWithTimeout(20*time.Second, binary, "--version")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return ParseVersion(string(out))
}

// search: `name` in PATH, "" otherwise.
func search(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}
