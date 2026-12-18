package codex

// `odea cale codex <event>`: Codex's hooks (hooks.go).
//
//   - demarrer (SessionStart, at the first turn of a session — not when the TUI
//     opens, measured): the session is handed to the service, which declares it,
//     reads its welcome sheet and delivers it; the answer goes out as
//     `hookSpecificOutput.additionalContext` (Codex adds it as a developer
//     message, measured);
//   - stop (Stop): the fallback box collected (daemon unreachable) as
//     `decision: block` — Codex continues with this text as a new prompt; never
//     twice in a row (`stop_hook_active`); otherwise `{}` (Codex requires JSON);
//   - fin (SessionEnd): the session marked as over, nothing else (3 s at most);
//   - permission (PermissionRequest): the requested tool and command noted for
//     the "Pour toi" card. No decision is returned: the human approves or
//     refuses, in Codex.
//
// Identity comes only from the input's `session_id` (the Codex thread): the
// daemon passes its own environment on to its hooks (measured: the
// ODEA_SESSION_* of the session that started it were there), so no inherited
// ODEA_* is read, neither ODEA_ROLE nor ODEA_REPO. Always exit code 0: a hook
// never blocks Codex on an Odea error.

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
)

// startTimeout: declaration, welcome sheet and delivery take-up, service side.
const startTimeout = 45 * time.Second

// Events: contract.Shim.
func (*Codex) Events() []string {
	return []string{"start", "stop", "end", "permission", "demarrer", "fin"}
}

// Run: contract.Shim.
func (c *Codex) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			_, _ = fmt.Fprintf(errs, "odea shim codex %s : %T : %v\n", evt, r, r)
			if evt == "stop" {
				shim.Say(output, "{}")
			}
			code = 0
		}
	}()
	env := shim.EnvMap(environ)
	data := shim.JSONInput(stdin)
	switch evt {
	case "start", "demarrer":
		c.shimStart(data, env, svc, output)
	case "stop":
		shim.Say(output, c.shimStop(data, env, svc))
	case "end", "fin":
		if thread := threadOf(data); thread != "" {
			if err := markEnd(c.mailboxes, thread); err != nil {
				svc.Log(fmt.Sprintf("codex: end of %s… not recorded (%v)", contract.Prefix(thread, 8), err))
			}
		}
	case "permission":
		c.shimPermission(data)
	}
	return 0
}

// threadOf: the input's `session_id`, if readable.
func threadOf(data map[string]any) string {
	f := strings.TrimSpace(shim.String(data["session_id"]))
	if !ThreadRe.MatchString(f) {
		return ""
	}
	return f
}

// sayContext: the only output of SessionStart, in JSON.
func sayContext(w io.Writer, text string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return
	}
	shim.Say(w, pyjson.Dumps(pyjson.O("hookSpecificOutput",
		pyjson.O("hookEventName", "SessionStart", "additionalContext", t)), -1))
}

// pidCodex: the Codex process in the hook shim's ancestry (the daemon, or the
// TUI with --no-daemon); 0: none.
func pidCodex(m contract.Machine, start int) int {
	pid := start
	for i := 0; i < shim.MaxAncestors && pid > 1; i++ {
		if argv, err := m.CommandLine(pid); err == nil && IsCodex(argv) {
			return pid
		}
		p, err := m.Parent(pid)
		if err != nil {
			return 0
		}
		pid = p
	}
	return 0
}

// sourceOf: the source of the SessionStart hook (startup, resume, clear,
// compact, fork) in the welcome vocabulary: fork counts as a start (a new
// thread).
func sourceOf(data map[string]any) string {
	switch s := strings.TrimSpace(shim.String(data["source"])); s {
	case "resume", "clear", "compact":
		return s
	}
	return "startup"
}

func (c *Codex) shimStart(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer) {
	ignore := func(reason string) { svc.Log("hook ignored: " + reason) }
	if len(data) == 0 {
		ignore("Codex hook input empty or unreadable (expected JSON object with session_id)")
		return
	}
	thread := threadOf(data)
	if thread == "" {
		sayContext(output, "Odea — the Codex hook provided no session: session not declared; "+
			"the session continues without Odea.")
		ignore("Codex input missing readable session_id: identity comes only from it, never from inherited ODEA_SESSION_*")
		return
	}
	if env["ODEA_OFF"] == "1" {
		ignore("ODEA_OFF=1")
		return
	}
	if svc.Unsubscribed(thread) {
		ignore("unsubscribed (odea off) for Codex session " + contract.Prefix(thread, 8) + "…")
		return
	}
	cwd := strings.TrimSpace(shim.String(data["cwd"]))
	if cwd == "" {
		cwd, _ = os.Getwd() // Codex runs its hooks in the session directory
	}
	pid := pidCodex(c.machine, os.Getppid())
	if pid == 0 {
		sayContext(output, "Odea — Codex process not found in hook shim ancestry: session not "+
			"declared. The session continues without Odea.")
		ignore("Codex process not found in shim ancestry")
		return
	}
	source := sourceOf(data)
	if source == "resume" {
		eraseEnd(c.mailboxes, thread)
	}
	// Outside git the repository stays empty: the connector resolves the approved project. It comes from the directory alone:
	// ODEA_REPO would be the daemon's, not the session's.
	repo := machine.EffectiveRepository(cwd, "", machine.GitRoot)
	sig := contract.Signal{Tool: Tool, Key: thread, PID: pid, WithPID: true, Cwd: cwd, Source: source, Repository: repo}
	// A thread this connector spawned: the role, repository and action asked at
	// spawn (the daemon's environment cannot carry them).
	if rec, ok := readLaunchRecord(c.mailboxes, thread); ok {
		sig.Role, sig.Action = rec.Role, rec.Action
		if rec.Repository != "" {
			sig.Repository = rec.Repository
		}
	}
	resp := svc.Send(contract.SignalStart, sig, startTimeout, true)
	if resp == nil {
		sayContext(output, "Odea unavailable: connector stopped (for the machine owner: "+
			c.machine.LogHint()+"). The session continues without Odea.")
		ignore("connector unreachable (" + c.machine.LogHint() + ")")
		return
	}
	if r := shim.String(resp["refusal"]); r != "" {
		ignore("refused by machine service (" + r + ")")
	}
	sayContext(output, local.Response(resp).Output())
}

// shimStop: the fallback box, collected at the end of a turn.
func (c *Codex) shimStop(data map[string]any, env map[string]string, svc contract.ShimService) string {
	if pyjson.Truthy(data["stop_hook_active"]) {
		return "{}"
	}
	thread := threadOf(data)
	if thread == "" || env["ODEA_OFF"] == "1" || svc.Unsubscribed(thread) {
		return "{}"
	}
	l := collectLetters(mailboxOf(c.mailboxes, thread))
	if len(l) == 0 {
		return "{}"
	}
	var t []string
	for _, x := range l {
		t = append(t, x.Text)
	}
	return pyjson.Dumps(pyjson.O("decision", "block", "reason",
		"Odea — messages received during your turn (Codex daemon was not reachable):\n\n"+
			strings.Join(t, "\n\n")), -1)
}

// shimPermission: notes the request (never a decision).
func (c *Codex) shimPermission(data map[string]any) {
	thread := threadOf(data)
	if thread == "" {
		return
	}
	p := Permission{Tool: shim.String(data["tool_name"]), At: time.Now().UTC().Format(time.RFC3339)}
	if in, ok := data["tool_input"].(map[string]any); ok {
		p.Description = shim.String(in["command"])
		if p.Description == "" {
			p.Description = shim.String(in["description"])
		}
	}
	p.Tool = contract.Truncate(strings.TrimSpace(p.Tool), 60)
	p.Description = contract.Truncate(strings.TrimSpace(p.Description), contract.MaxPermissionDescription)
	_ = notePermission(c.mailboxes, thread, p)
}
