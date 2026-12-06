// The role of a Claude Code session no longer goes through the environment of a
// `claude --bg`.
//
// `claude --bg` does not start the session itself: it hands it to the
// `claude daemon run` daemon, which serves it from a process prepared in advance
// (`claude bg-spare`, under `claude bg-pty-host`). This process inherits the
// environment of the DAEMON, born from the first `claude --bg` of the series:
// that of this first spawn, and not that of the spawn in progress (measured on
// CLI 2.1.295: AGORA_ROLE=devops in every session, neither the role nor the
// AGORA_OFF of the spawn). Therefore:
//   - the connector no longer puts a role in the environment of a `claude --bg`
//     (BgLaunchEnv): a daemon born from it stays neutral;
//   - the role of a conversation spawned by Agora comes from its table
//     (claude-lancees.json, `role`), matched by the session key, on each hook
//     shim signal (FixSignal, before declaration);
//   - the AGORA_ROLE of a session served by the daemon is never its own: unknown
//     to the table, it is declared without a role. If the hook shim speaks before
//     the spawn knows the key, Agora sets the role of the spawn on attachment
//     (services/lancement/apres.py).
//
// At `SessionStart`, the table does not know the job yet (it is only known when
// `claude --bg` returns, ~2 s after the hook). The job is in the hook environment
// (`CLAUDE_JOB_DIR`), and the CLI has already written its `state.json` with the
// name set by `-n` — `agora-<action>-<role>` (`domain/lancement.nom_session`):
// the session carries the action number in its declaration, Agora attaches it at
// once. Otherwise, as before: attached when the action returns.
package claude

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// maxJobState: the `state.json` of a job read, at most (it carries the spawn
// prompt: a few KB usually).
const maxJobState = 64 * 1024

// launchNameRe: the name of a session spawned by Agora (`-n`), and its action
// number.
var launchNameRe = regexp.MustCompile(`^agora-(\d+)(-|$)`)

// BgLaunchEnv: the environment of a `claude --bg` (spawn, background
// wake-up) — that of LaunchEnv, without any AGORA_ROLE: neither that of the
// spawn, nor one inherited from the connector or its configuration.
func BgLaunchEnv(base []string, extra map[string]string) []string {
	without := make(map[string]string, len(extra))
	for k, v := range extra {
		if k != "AGORA_ROLE" {
			without[k] = v
		}
	}
	return machine.LaunchEnv(base, append(append([]string(nil), discardedEnv...), "AGORA_ROLE"), without, "")
}

// ServedByDaemon: is the session (its command line, and its parent's) served
// by the Claude Code daemon? A spare (`claude bg-spare`), or a process whose
// parent is the daemon's terminal host (`claude bg-pty-host`) or the daemon
// (`claude daemon run`). Only these two levels count: a `claude` started from the
// shell of a background session has its own environment.
func ServedByDaemon(session, parent []string) bool {
	if subcommand(session) == "bg-spare" {
		return true
	}
	switch subcommand(parent) {
	case "bg-pty-host", "bg-spare":
		return true
	case "daemon":
		return len(parent) > 2 && parent[2] == "run"
	}
	return false
}

// subcommand: the subcommand of a `claude …` command line, or "". The
// daemon's spare and terminal host rewrite their title: their first word is
// "claude bg-spare" ("claude bg-pty-host"), followed by `--bg-spare …` (measured
// in /proc, CLI 2.1.295).
func subcommand(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	if f := strings.Fields(argv[0]); len(f) == 2 && f[0] == "claude" {
		return f[1]
	}
	if len(argv) < 2 || strings.TrimSuffix(filepath.Base(argv[0]), ".exe") != "claude" {
		return ""
	}
	return argv[1]
}

// SessionRole: the role to declare — that of the spawn when the table knows
// one; otherwise none for a session served by the daemon (its AGORA_ROLE is the
// daemon's); otherwise the one the hook shim read.
func SessionRole(signalRole, launchRole string, daemon bool) string {
	switch {
	case launchRole != "":
		return launchRole
	case daemon:
		return ""
	}
	return signalRole
}

// FixSignal: contract.SignalFix — the role of the signal, before it is
// used (declaration, pause, link to the table).
func (c *Claude) FixSignal(sig contract.Signal) contract.Signal {
	launchRole, launchRepo, launched := "", "", false
	c.lmu.Lock()
	// Only a conversation SPAWNED by Agora (a `--bg` job) has a spawn role; that of
	// a conversation linked by a hook shim is only the AGORA_ROLE read when it was
	// linked (previously the daemon's): the signal of the moment is as good.
	if r := c.byKey(sig.Key); r != nil && jobRe.MatchString(r.Job) {
		launchRole, launchRepo, launched = r.Role, r.Repository, true
	}
	c.lmu.Unlock()
	if !launched && sig.Action == 0 && sig.Job != "" && sig.Source == "startup" {
		sig.Action = c.birth(sig)
	}
	daemon := c.servedByDaemon(sig)
	sig.Role = SessionRole(sig.Role, launchRole, daemon)
	sig.Repository = SessionRepository(sig.Repository, launchRepo, launched, daemon, func() bool { return sig.Cwd == "" || c.root1(sig.Cwd) != "" })
	return sig
}

// birth: the action number of a `--bg` session the table does not know yet,
// read from its job state; the path taken goes to the machine log. 0: unknown,
// Agora will attach it when the action returns.
func (c *Claude) birth(sig contract.Signal) int64 {
	n, reason := JobAction(c.root, sig.Job, sig.Key)
	if n > 0 {
		c.journal("naissance : action %d (CLAUDE_JOB_DIR, job %s)", n, sig.Job)
	} else {
		c.journal("unknown spawn origin at startup (%s)", reason)
	}
	return n
}

// JobAction: the action number of the spawn of a Claude Code job, drawn from
// the `name` of `<root>/jobs/<job>/state.json`; otherwise 0 and the reason. The
// job must be a job (`jobRe`) and the prefix of the session key: a
// `CLAUDE_JOB_DIR` inherited from elsewhere does not designate this conversation.
func JobAction(root, job, key string) (int64, string) {
	if !jobRe.MatchString(job) {
		return 0, "unreadable job \"" + job + "\""
	}
	if !strings.HasPrefix(key, job) {
		return 0, "job " + job + " outside session key"
	}
	f, err := os.Open(filepath.Join(root, "jobs", job, "state.json"))
	if err != nil {
		return 0, "no state.json for job " + job
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxJobState+1))
	if err != nil || len(b) > maxJobState {
		return 0, "state.json for job " + job + " unreadable or too large"
	}
	var st struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(b, &st) != nil {
		return 0, "state.json for job " + job + " unreadable"
	}
	if st.Name == "" {
		return 0, "state.json of job " + job + " has no name"
	}
	m := launchNameRe.FindStringSubmatch(st.Name)
	if m == nil {
		return 0, "name \"" + st.Name + "\" is not a spawn name"
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || n <= 0 {
		return 0, "name \"" + st.Name + "\" is not a spawn name"
	}
	return n, ""
}

// root1: the git root of the directory, "" outside a repository.
func (c *Claude) root1(cwd string) string {
	if cwd == "" {
		return ""
	}
	if c.gitRoot != nil {
		return c.gitRoot(cwd)
	}
	return machine.GitRoot(cwd)
}

// SessionRepository: the repository to declare. Like the role, that of a
// conversation spawned by Agora comes from its table: the AGORA_REPO of a session
// served by the daemon is the daemon's. Without a spawn repository (spawn by
// directory): the directory's git repository if there is one (returned empty, the
// hook shim deduces it from the root), otherwise "aucun" — a session without a
// repository, like a terminal that sets AGORA_REPO=aucun. A session served by the
// daemon but absent from the table (the hook shim spoke before Start knew the
// key, or a `claude --bg` started by hand) is treated the same way: its
// AGORA_REPO is ignored, outside a git repository it is declared "aucun". A
// terminal session, outside the table, keeps its signal as is.
// inRepo: true if the directory is in a git repository (or unknown).
func SessionRepository(signalRepo, launchRepo string, launched, daemon bool, inRepo func() bool) string {
	switch {
	case !launched && !daemon:
		return signalRepo
	case launchRepo != "":
		return launchRepo
	case !daemon && signalRepo != "":
		return signalRepo
	case inRepo():
		return ""
	}
	return "aucun"
}

// servedByDaemon: ServedByDaemon on the signal's process and its parent; a
// missing primitive (a system that cannot tell): no.
func (c *Claude) servedByDaemon(sig contract.Signal) bool {
	if !sig.WithPID || sig.PID <= 1 || c.machine == nil {
		return false
	}
	session, err := c.machine.CommandLine(sig.PID)
	if err != nil {
		return false
	}
	var parent []string
	if p, err := c.machine.Parent(sig.PID); err == nil && p > 1 {
		parent, _ = c.machine.CommandLine(p)
	}
	return ServedByDaemon(session, parent)
}
