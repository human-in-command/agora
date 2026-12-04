// Package cursor carries the connector's two Cursor adapters, according to the
// field specification measured on a Windows machine: the IDE and its CLI have
// neither the same authentication, nor the same hooks, nor the same way of
// living.
//
//   - `cursor-ide` (ide.go): the IDE has no process per conversation; a
//     conversation declares itself through the `sessionStart` hook of
//     `~/.cursor/hooks.json` (hooks.go, merged, never overwritten), identified by
//     its `conversation_id`, and is served through its turn hooks: `stop`
//     (`followup_message`, wake-up at the end of a turn), `beforeSubmitPrompt`
//     and `postToolUse` (`additional_context`, in the middle of a turn) — the
//     hook shim (shim.go) collects a mailbox the connector fills (mailbox.go);
//   - `cursor-agent` (agent.go): the CLI, spawned by the connector
//     (`-p … --output-format json --workspace <repository> --force --approve-mcps`),
//     which declares it itself (no hook fires in `-p`) with the returned
//     `session_id`, serves it by resuming it (`--resume <session_id>`) and stops
//     it by killing the process tree of its turn (turn.go).
//
// Guard rails (spec §5): identity comes from `conversation_id` or the returned
// `session_id`, never from an inherited AGORA_SESSION_*; never cursor-agent
// outside a chosen git repository; `--trust` only comes from the connector's
// judgement (confirmed root). Each turn carries `--force` and `--approve-mcps`;
// the configuration may quote them, they are not repeated. `~/.cursor/mcp.json` is
// never read nor written. Each turn translates the directory's `.mcp.json` into
// `<directory>/.cursor/mcp.json` if it carries the `agoraMcp` mark, or if it does
// not exist. A file without this mark is not modified. A headersHelper is
// executed; its value stays in the turn's environment
// (`AGORA_MCP_<SERVER>_<HEADER>`), and the file only carries `${env:…}`.
// `cli-config.json` is never read in this package: it carries the token. One
// exception, in the `installation` package only: installation merges
// `Shell(agora)` into `permissions.allow`, and uninstallation removes it —
// nothing else in this file. Another exception: on Linux and macOS, when a turn
// starts and when it ends, the permissions of `~/.cursor` (0700) and of
// `cli-config.json` (0600) are tightened if they exceed them — chmod only, the
// content is not opened. This package only touches, in `~/.cursor`, `hooks.json`,
// the list of directories of `chats/`, and these permissions.
//
// Outside Windows, the paths are assumed (spec §2): an absent tool is simply not
// detected.
package cursor

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/shim"
)

// The two tools (agent_type).
const (
	IDETool   = "cursor-ide"
	AgentTool = "cursor-agent"
)

var (
	// VersionRe: a version as the IDE or the CLI return it.
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// cliVersionRe: the dated version of the CLI (`2026.05.20-2b5dd59`), which
	// distinguishes it from the IDE in `cursor_version` (spec §3).
	cliVersionRe = regexp.MustCompile(`^[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9A-Za-z]+$`)
	// ConversationRe: a `conversation_id` or a `session_id` (uuid).
	ConversationRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{7,63}$`)
)

// IsCLIVersion: is `cursor_version` that of the CLI?
func IsCLIVersion(v string) bool { return cliVersionRe.MatchString(strings.TrimSpace(v)) }

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// NormalizeRoot: a `workspace_roots` directory as a system path. The IDE
// gives it as a URI (`/c:/Sources/x`), the CLI as a Windows path
// (`C:\Users\clara`), the case of the drive letter following the caller (spec
// §2-3): on Windows, `C:\Sources\x` in all cases.
func NormalizeRoot(r, goos string) string {
	r = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r), "file://"))
	if r == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(r), "%3a") {
		if u, err := url.PathUnescape(r); err == nil {
			r = u
		}
	}
	if goos != "windows" {
		if r != "/" {
			r = strings.TrimRight(r, "/")
		}
		return r
	}
	r = strings.ReplaceAll(r, "/", `\`)
	if len(r) >= 3 && r[0] == '\\' && isLetter(r[1]) && r[2] == ':' {
		r = r[1:]
	}
	if len(r) >= 2 && isLetter(r[0]) && r[1] == ':' {
		r = strings.ToUpper(r[:1]) + r[1:]
		if len(r) == 2 {
			r += `\`
		}
		if len(r) > 3 {
			r = strings.TrimRight(r, `\`)
		}
	}
	return r
}

// HookRoot: the working directory of a hook — `workspace_roots`, otherwise
// CURSOR_PROJECT_DIR. Never the hook's current directory: it is `~/.cursor`
// (measured).
func HookRoot(data map[string]any, env map[string]string, goos string) string {
	if l, ok := data["workspace_roots"].([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				if r := NormalizeRoot(s, goos); r != "" {
					return r
				}
			}
		}
	}
	return NormalizeRoot(env["CURSOR_PROJECT_DIR"], goos)
}

// anyBase: the last segment of a Windows or POSIX path.
func anyBase(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// IsCursorProcess: the command line of an IDE process (`Cursor.exe`, its
// utility processes, `Cursor Helper` on macOS) — never that of the CLI (`node`).
func IsCursorProcess(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	b := strings.TrimSuffix(strings.ToLower(anyBase(argv[0])), ".exe")
	return b == "cursor" || strings.HasPrefix(b, "cursor helper")
}

// pidCursor: the main Cursor in the ancestry of `depart` — the farthest of a
// run of Cursor processes (the hook is the child of powershell, itself the child
// of the window's Node service, child of the main Cursor.exe); 0: none.
func pidCursor(m contract.Machine, start int) int {
	pid, found := start, 0
	for i := 0; i < shim.MaxAncestors && pid > 1; i++ {
		argv, err := m.CommandLine(pid)
		if err == nil && IsCursorProcess(argv) {
			found = pid
		} else if found != 0 {
			return found
		}
		p, err := m.Parent(pid)
		if err != nil {
			break
		}
		pid = p
	}
	return found
}

// joinPath: a path for `goos` (tests compose Windows paths on Linux).
func joinPath(goos string, parts ...string) string {
	if goos == "windows" {
		for i := range parts {
			if i > 0 {
				parts[i] = strings.Trim(parts[i], `\`)
			} else {
				parts[i] = strings.TrimRight(parts[i], `\`)
			}
		}
		return strings.Join(parts, `\`)
	}
	return filepath.Join(parts...)
}

// cursorFolder: `~/.cursor`.
func cursorFolder() string { return filepath.Join(machine.PersonalFolder(), ".cursor") }

// SkillDirs: contract.SkillsRead, for both adapters — the skills Cursor
// lists: `~/.cursor/skills`, `~/.claude/skills` (the `sentinel-agora` skill of a
// remote machine was listed there by Cursor) and `~/.claude/skills/synced`
// (tested), whose skills may be stored one level lower, by bucket
// (`synced/<bucket>/<name>/SKILL.md`, on a Linux server). A bucket that is a link
// is not followed.
func SkillDirs(home string) []string {
	synced := filepath.Join(home, ".claude", "skills", "synced")
	out := []string{filepath.Join(home, ".cursor", "skills"), filepath.Join(home, ".claude", "skills"), synced}
	if buckets, err := os.ReadDir(synced); err == nil {
		for _, s := range buckets {
			if s.IsDir() {
				out = append(out, filepath.Join(synced, s.Name()))
			}
		}
	}
	return out
}

func (*IDE) SkillDirs() []string   { return SkillDirs(machine.PersonalFolder()) }
func (*Agent) SkillDirs() []string { return SkillDirs(machine.PersonalFolder()) }

// firstFile: the first candidate that is a file.
func firstFile(candidates []string) string {
	for _, c := range candidates {
		if c != "" && machine.IsRegularFile(c) {
			return c
		}
	}
	return ""
}

// versionCache: the version read from a binary, kept as long as the binary does
// not change (one hour at most) — detection comes back often, and `--version`
// starts Node.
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

// versionOf: `<binary> --version`, the first line if it is a version.
func versionOf(binary string, args ...string) string {
	cmd, end := machine.CommandWithTimeout(20*time.Second, binary, append(args, "--version")...)
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	if l := strings.Fields(string(out)); len(l) > 0 && VersionRe.MatchString(l[0]) {
		return l[0]
	}
	return ""
}

// search: `nom` in the PATH, "" otherwise.
func search(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}
