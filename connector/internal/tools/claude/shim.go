package claude

// `agora cale claude <event>` (formerly `agora-hook`), ported as is (moved from
// `cmd/agora/cale.go`, which carried both tools). The hook shim reads no token
// and never calls Agora: it talks to the service through its local socket
// (contract.ShimService, given by `cmd/agora`), and only the service declares the
// session, reads the welcome sheet and delivers it. Always exit code 0 (a code 2
// would block the tool under PreToolUse); an error is one line on standard error.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
)

// Hook shim settings.
const (
	startTimeout = 45 * time.Second // declaration, welcome sheet and delivery take-up, service side
	pauseTimeout = 15 * time.Second
)

// unavailable: the message when the connector does not answer — the log hint
// specific to the system ("systemctl --user status agora" was once shown on all
// three systems).
func unavailable(m contract.Machine) string {
	return "Agora unavailable: connector stopped (for the machine owner: " + m.LogHint() + "). " +
		"The session continues without Agora."
}

// Events: contract.Shim.
func (*Claude) Events() []string {
	return []string{"start", "pause", "pre-tool", "permission", "stop", "demarrer", "avant-outil"}
}

// Run: contract.Shim.
func (c *Claude) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil { // never block: neither the session nor the tool
			fmt.Fprintf(errs, "agora shim claude %s : %T : %v\n", evt, r, r)
			code = 0
		}
	}()
	env := shim.EnvMap(environ)
	data := shim.JSONInput(stdin)
	if launchedByCursor(data) {
		// Never any declaration, delivery or blocking. Only the start logs it
		// (pre-tool runs on every tool).
		if evt == "start" || evt == "demarrer" {
			svc.Log("hook ignored: " + cursorReason)
		}
		return 0
	}
	switch evt {
	case "start", "demarrer":
		return shimStart(data, env, svc, output, c.machine)
	case "pause":
		return shimPause(data, env, svc, output, c.machine)
	case "pre-tool", "avant-outil":
		return shimBeforeTool(data, output)
	case "permission": // (permission_hook.go)
		return c.shimPermission(data, env, svc, output)
	case "stop":
		return shimStop(data, env, svc, output, c.machine)
	}
	return 0
}

// cursorReason: the logged reason of a Claude hook run by Cursor. The Cursor
// connector exists, so the former parenthesis that said otherwise no longer held.
const cursorReason = "Claude hook launched by Cursor"

// launchedByCursor: Cursor runs Claude Code's hooks for compatibility and sends
// cursor_version / conversation_id on standard input — fields Claude Code never
// sends (it sends session_id, transcript_path, cwd, hook_event_name,
// permission_mode, source…; session_id is common). Only standard input decides:
// CURSOR_VERSION in the environment would also be inherited by a real Claude Code
// started in Cursor's integrated terminal, which would then be silently ignored.
func launchedByCursor(data map[string]any) bool {
	return strings.TrimSpace(chain(data["cursor_version"])) != "" || strings.TrimSpace(chain(data["conversation_id"])) != ""
}

func chain(v any) string { return shim.String(v) }

// -- ancestry (mode and non-interactive spawn) -------------------------------------

// ancestorsMode follows `mode_from_ancestors`.
func ancestorsMode(m contract.Machine) string {
	r, _ := shim.Ancestors(m, os.Getppid(), func(args []string) (string, bool) {
		for _, a := range args {
			if a == "--dangerously-skip-permissions" {
				return "bypassPermissions", true
			}
		}
		for i, a := range args {
			if a == "--permission-mode" && i+1 < len(args) {
				return args[i+1], true
			}
			if strings.HasPrefix(a, "--permission-mode=") {
				return strings.SplitN(a, "=", 2)[1], true
			}
		}
		return "", false
	})
	return r
}

// nonInteractiveLaunch follows `lancement_non_interactif`: a bare `claude -p`
// (bounded task); stream-driven sessions (`--sdk-url`, `--input-format`) are real
// conversations.
func nonInteractiveLaunch(env map[string]string, m contract.Machine) bool {
	if m == nil || env["AGORA_DECLARE_PRINT"] == "1" {
		return false
	}
	r, _ := shim.Ancestors(m, os.Getppid(), func(args []string) (string, bool) {
		p := false
		for _, a := range args {
			if a == "-p" || a == "--print" {
				p = true
			}
		}
		if !p {
			return "", false
		}
		for _, a := range args {
			if a == "--sdk-url" || strings.HasPrefix(a, "--sdk-url=") || strings.HasPrefix(a, "--input-format") {
				return "non", true
			}
		}
		return "oui", true
	})
	return r == "oui"
}

// -- the session signal ------------------------------------------------------------

func sessionSignal(data map[string]any, env map[string]string, m contract.Machine) contract.Signal {
	sig := contract.Signal{Tool: "claude-code", Key: strings.TrimSpace(chain(pyjson.Or(data["session_id"], "")))}
	if pid := env["CLAUDE_PID"]; pid != "" && shim.IsASCIIDigits(pid) {
		var n int
		fmt.Sscan(pid, &n)
		sig.PID, sig.WithPID = n, true
	}
	cwd := chain(data["cwd"])
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	sig.Cwd = cwd
	mode := chain(data["permission_mode"])
	if mode == "" {
		mode = ancestorsMode(m)
	}
	src := chain(data["source"])
	if src == "" {
		src = "startup"
	}
	sig.Source = src
	sig.Mode, sig.Socket, sig.Token = mode, env["CLAUDE_CODE_MESSAGING_SOCKET"], env["CLAUDE_CODE_MESSAGING_TOKEN"]
	sig.Repository = strings.TrimSpace(env["AGORA_REPO"])
	sig.Role = strings.Join(strings.Fields(env["AGORA_ROLE"]), " ")
	sig.Shell = env["SHELL"]
	// A `claude --bg` session has its job in the hook environment
	// (`~/.claude/jobs/<job>`); the adapter derives its spawn from it
	// (FixSignal), the hook shim only passes it on.
	if d := strings.TrimSpace(env["CLAUDE_JOB_DIR"]); d != "" {
		sig.Job = filepath.Base(d)
	}
	return sig
}

var (
	envNameRe  = regexp.MustCompile(`^AGORA_[A-Z_]+$`)
	envValueRe = regexp.MustCompile(`^[A-Za-z0-9._:/@#-]*$`)
)

// envLines follows `lignes_env`: the `export` lines for $CLAUDE_ENV_FILE.
func envLines(variables map[string]any, env map[string]string, goos string) []string {
	var out []string
	keys := make([]string, 0, len(variables))
	for k := range variables {
		keys = append(keys, k)
	}
	// The service's order: AGORA_SESSION_ID, then AGORA_SESSION_CODE.
	order := func(k string) int {
		switch k {
		case "AGORA_SESSION_ID":
			return 0
		case "AGORA_SESSION_CODE":
			return 1
		}
		return 2
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && (order(keys[j]) < order(keys[j-1]) || (order(keys[j]) == order(keys[j-1]) && keys[j] < keys[j-1])); j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	for _, k := range keys {
		v := chain(variables[k])
		if envNameRe.MatchString(k) && envValueRe.MatchString(v) {
			out = append(out, "export "+k+"="+v)
		}
	}
	d := env["AGORA_BIN_DIR"]
	if d == "" {
		d = "~/.local/bin"
	}
	folder := filepath.Clean(machine.Expand(d))
	present := false
	for _, p := range strings.Split(env["PATH"], string(os.PathListSeparator)) {
		if p != "" && filepath.Clean(machine.Expand(p)) == folder {
			present = true
		}
	}
	if l := pathLine(goos, folder, local.Exists(filepath.Join(folder, "agora")), present); l != "" {
		out = append(out, l)
	}
	return out
}

// pathLine: the line that puts the binary's directory in the session's PATH,
// or "". Nothing on Windows: `agora installer` puts %USERPROFILE%\.agora\bin in
// the HKCU Path there, which every session inherits, and a `C:\…:$PATH` line
// would be wrong under Git Bash.
func pathLine(goos, folder string, exists, present bool) string {
	if goos == "windows" || !exists || present {
		return ""
	}
	return `export PATH="` + folder + `:$PATH"`
}

func trueJSON(v any) bool { return pyjson.Truthy(v) }

func shimStart(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer, m contract.Machine) int {
	// Each exit without a declaration leaves its line in the machine log, even when
	// silent for the session.
	ignore := func(reason string) int {
		svc.Log("hook ignored: " + reason)
		return 0
	}
	if len(data) == 0 {
		return ignore("hook input empty or unreadable (expected JSON object on stdin with session_id)")
	}
	if trueJSON(data["agent_id"]) {
		return ignore("subagent (agent_id " + chain(data["agent_id"]) + "): does not speak on Agora")
	}
	if nonInteractiveLaunch(env, m) {
		return ignore("claude -p, non-interactive launch") // not a conversation
	}
	if env["AGORA_OFF"] == "1" {
		shim.Say(output, "Agora — AGORA_OFF=1: session not declared (to re-enable, unset AGORA_OFF; "+
			"see agora help).")
		return ignore("AGORA_OFF=1")
	}
	sig := sessionSignal(data, env, m)
	key := sig.Key
	if key == "" {
		shim.Say(output, "Agora — hook input missing session_id: session not declared.")
		return ignore("input missing session_id")
	}
	if svc.Unsubscribed(key) {
		shim.Say(output, "Agora — saved opt-out (agora off) for this conversation: session not "+
			"declared. To re-enable: agora on, then resume or compact the conversation.")
		return ignore("unsubscribed (agora off) for session " + contract.Prefix(key, 8) + "…")
	}
	if !sig.WithPID {
		shim.Say(output, "Agora — CLAUDE_PID missing from hook environment: session not declared.")
		return ignore("CLAUDE_PID missing from environment")
	}
	resp := local.Response(svc.Send(contract.SignalStart, sig, startTimeout, true))
	if resp == nil {
		shim.Say(output, unavailable(m))
		return ignore("connector unreachable (" + m.LogHint() + ")")
	}
	if s := resp.Output(); s != "" {
		if !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		io.WriteString(output, s)
	}
	if r := chain(resp["refusal"]); r != "" {
		ignore("refused by machine service (" + r + ")")
	}
	envVars, _ := resp["env"].(map[string]any)
	lines := envLines(envVars, env, m.Name())
	if f := env["CLAUDE_ENV_FILE"]; f != "" && len(lines) > 0 {
		if fh, err := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fh.WriteString(strings.Join(lines, "\n") + "\n")
			fh.Close()
		}
	}
	return 0
}

func shimPause(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer, m contract.Machine) int {
	if len(data) == 0 || trueJSON(data["agent_id"]) || env["AGORA_OFF"] == "1" {
		return 0
	}
	if nonInteractiveLaunch(env, m) {
		return 0 // `claude -p`: never declared, nothing to suspend
	}
	sig := sessionSignal(data, env, m)
	key := sig.Key
	if key == "" || svc.Unsubscribed(key) || !sig.WithPID {
		return 0
	}
	resp := local.Response(svc.Send(contract.SignalPause, sig, pauseTimeout, false))
	if resp == nil {
		shim.Say(output, "Agora — pause not set: connector stopped — compaction continues, a message "+
			"may still be dropped off when the connector returns.")
		return 0
	}
	if s := resp.Output(); s != "" {
		shim.Say(output, s)
	}
	return 0
}

// shimBeforeTool follows `avant_outil`: refuses (deny, with the reason) a
// writing `agora` command from a subagent; the main agent exits right away (no
// decision: never `allow`).
func shimBeforeTool(data map[string]any, output io.Writer) int {
	if !trueJSON(data["agent_id"]) {
		return 0
	}
	g, _ := grammar.Embedded()
	isWrite := func(argv []string, name string) bool {
		if g == nil {
			return false // unreadable grammar: nothing is a write (fail open)
		}
		return g.Writing(name, argv)
	}
	if reason := shim.SubagentRefusal(data, isWrite); reason != "" {
		shim.Say(output, pyjson.Dumps(pyjson.O("hookSpecificOutput", pyjson.O("hookEventName", "PreToolUse",
			"permissionDecision", "deny", "permissionDecisionReason", reason)), -1))
	}
	return 0
}

// shimStop asks the connector whether work was merged into the repository's
// main branch since startup and, at most once per session, blocks the turn end
// with the repository question so the agent can update or verify its sheet.
func shimStop(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer, m contract.Machine) int {
	if len(data) == 0 || trueJSON(data["stop_hook_active"]) || trueJSON(data["agent_id"]) || env["AGORA_OFF"] == "1" {
		return 0
	}
	if nonInteractiveLaunch(env, m) {
		return 0
	}
	key := strings.TrimSpace(chain(pyjson.Or(data["session_id"], "")))
	if key == "" || svc.Unsubscribed(key) {
		return 0
	}
	resp := svc.Send(contract.SignalEndCheck, contract.Signal{Tool: "claude-code", Key: key}, 5*time.Second, false)
	if resp == nil || !pyjson.Truthy(resp["ask"]) {
		return 0
	}
	if question := strings.TrimSpace(chain(resp["question"])); question != "" {
		shim.Say(output, pyjson.Dumps(pyjson.O("decision", "block", "reason", question), -1))
	}
	return 0
}
