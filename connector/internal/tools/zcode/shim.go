package zcode

// `odea cale zcode <event>` (formerly `agora-hook-zcode`), ported as is (moved
// from `cmd/agora/cale.go`). ZCode no longer declares itself (former version:
// `POST /api/v3/sessions` with the token): its hook shim goes through the service,
// like Claude Code.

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

const (
	startTimeout   = 45 * time.Second
	depositTimeout = 3 * time.Second // the list of ZCode repositories, service side
)

// unavailable: the message when the connector does not answer — the log hint
// specific to the system ("systemctl --user status odea" was once shown on all
// three systems).
func unavailable(m contract.Machine) string {
	return "Odea unavailable: connector stopped (for the machine owner: " + m.LogHint() + "). " +
		"The session continues without Odea."
}

// Events: contract.Shim.
func (*ZCode) Events() []string { return []string{"start", "prompt", "stop", "demarrer", "invite"} }

// Run: contract.Shim.
func (z *ZCode) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			_, _ = fmt.Fprintf(errs, "odea shim zcode %s : %T : %v\n", evt, r, r)
			code = 0
		}
	}()
	env := shim.EnvMap(environ)
	data := shim.JSONInput(stdin)
	switch evt {
	case "start", "demarrer":
		return welcomeShim(data, env, false, svc, output, errs, z.machine)
	case "prompt", "invite":
		return promptShim(data, env, svc, output, errs, z.machine)
	case "stop":
		return shimStop(data, env, svc, output)
	}
	return 0
}

func chain(v any) string { return shim.String(v) }

// CutLine: the last line of a context cut by sayContext.
const CutLine = "[… truncated by Odea: odea welcome --full]"

// sayContext follows `say_context`: the ONLY accepted output, an
// additionalContext JSON (raw text does not enter ZCode's context). Last guard:
// the output (final newline included) fits within MaxHookOutput — beyond it, ZCode
// cuts it and its JSON.parse fails silently. The text loses lines from the end,
// then takes CutLine: ZCode always receives valid JSON.
func sayContext(w io.Writer, lines []string) {
	t := strings.TrimSpace(strings.Join(lines, "\n"))
	if t != "" {
		shim.Say(w, boundedContext(t, MaxHookOutput))
	}
}

// boundedContext: the additionalContext JSON of `t`, in at most `max` bytes with its
// final newline.
func boundedContext(t string, max int) string {
	j := pyjson.Dumps(pyjson.O("additionalContext", t), -1)
	if len(j)+1 <= max {
		return j
	}
	l := strings.Split(t, "\n")
	for len(l) > 0 {
		l = l[:len(l)-1]
		j = pyjson.Dumps(pyjson.O("additionalContext", strings.Join(append(l[:len(l):len(l)], CutLine), "\n")), -1)
		if len(j)+1 <= max {
			return j
		}
	}
	return pyjson.Dumps(pyjson.O("additionalContext", CutLine), -1)
}

func sessionZCode(data map[string]any, env map[string]string, withClaude bool) string {
	for _, v := range []any{data["session_id"], data["sessionId"]} {
		if s := chain(v); s != "" {
			return strings.TrimSpace(s)
		}
	}
	if s := env["ZCODE_SESSION_ID"]; s != "" {
		return strings.TrimSpace(s)
	}
	if withClaude {
		return strings.TrimSpace(env["CLAUDE_SESSION_ID"])
	}
	return ""
}

// allowedRepos: ODEA_ZCODE_REPOS (commas); EMPTY by default. This is only the
// last fallback of repoAllowed.
func allowedRepos(env map[string]string) map[string]bool {
	out := map[string]bool{}
	for _, r := range strings.Split(env["ODEA_ZCODE_REPOS"], ",") {
		if r = strings.TrimSpace(r); r != "" {
			out[r] = true
		}
	}
	return out
}

// repoAllowed: the connector carries the list of ZCode repositories (those of the
// roots confirmed by the user in the Machines view, and the conversations it
// spawned): the hook shim asks it. Without an answer (service stopped or old, or no
// list yet), last fallback: the local list (ODEA_ZCODE_REPOS), with a line on
// standard error (the hook's log).
func repoAllowed(repo, cwd string, pid int, env map[string]string, svc contract.ShimService, errs io.Writer) bool {
	sig := contract.Signal{Tool: "zcode", Repository: repo, Cwd: cwd}
	if pid > 1 {
		sig.PID, sig.WithPID = pid, true
	}
	why := "connector unreachable or does not support this signal"
	if resp := svc.Send(contract.SignalZCodeRepository, sig, depositTimeout, false); resp != nil {
		if b, ok := resp["allowed"].(bool); ok {
			return b
		}
		why = "connector does not have a project list for ZCode yet"
	}
	a := allowedRepos(env)
	ok := a["*"] || a[repo]
	_, _ = fmt.Fprintf(errs, "odea shim zcode: %s — falling back to local project list (%s: %v)\n", why, repo, ok)
	return ok
}

// Signals: contract.ExtraSignals — "zcode_depot" is the only signal ZCode
// adds to the service (it replaces the "zcode" name hardcoded in
// `cmd/agora/connecteur.go`, which now iterates generically over all tools).
func (*ZCode) Signals(v contract.RepositoryChecker, _ []contract.Tool) map[string]contract.SignalFunc {
	f := RepositorySignal(v)
	return map[string]contract.SignalFunc{
		contract.SignalZCodeRepository: func(raw any, pid int, aPID bool) (*pyjson.Object, error) { return f(raw, pid, aPID), nil },
	}
}

// RepositorySignal (moved from `cmd/agora/connecteur.go`: specific to ZCode, behind
// contract.RepositoryChecker rather than a direct import of the connector): the
// "zcode_repository" signal the hook shim asks the service for — is the conversation's
// repository allowed? `v`: the connector (its RepositoryAllowed method is enough).
// Called by Signals, above (contract.ExtraSignals).
func RepositorySignal(v contract.RepositoryChecker) func(any, int, bool) *pyjson.Object {
	return func(raw any, _ int, _ bool) *pyjson.Object {
		m, _ := raw.(map[string]any)
		repo, _ := m["repository"].(string)
		cwd, _ := m["cwd"].(string)
		allowed, known := v.RepositoryAllowed("zcode", repo, cwd)
		if !known {
			return pyjson.O("code", 0, "output", "", "allowed", nil, "reason", "connector does not have a project list for ZCode yet")
		}
		reason := "ZCode project on this machine"
		if !allowed {
			reason = "outside ZCode projects on this machine (confirmed roots in the Machines view)"
		}
		return pyjson.O("code", 0, "output", "", "allowed", allowed, "reason", reason)
	}
}

// pidZCode: the ZCode process in the hook shim's ancestry (0: none).
func pidZCode(m contract.Machine) int {
	pid := os.Getppid()
	for i := 0; i < shim.MaxAncestors && pid > 1; i++ {
		if argv, err := m.CommandLine(pid); err == nil && IsZCode(argv) {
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

// welcomeShim follows `accueil` of the ZCode hook: the filters here, the
// declaration, welcome sheet and delivery through the service.
func welcomeShim(data map[string]any, env map[string]string, liveWatch bool, svc contract.ShimService, output, errs io.Writer, m contract.Machine) int {
	// Each exit without a declaration leaves its line in the machine log, even when
	// silent for the session.
	ignore := func(reason string) int {
		svc.Log("hook ignored: " + reason)
		return 0
	}
	sess := sessionZCode(data, env, true)
	if sess == "" {
		// one line for the session (0 bytes suggested an empty welcome); the deliberately
		// silent outputs, below, stay so.
		sayContext(output, []string{"Odea — the ZCode hook provided no session: " +
			"session not declared; the session continues without Odea."})
		return ignore("input missing session_id (and ZCODE_SESSION_ID)")
	}
	if strings.HasPrefix(sess, "sess_subagent") {
		return ignore("ZCode subagent (" + contract.Prefix(sess, 20) + "): reports to its parent agent")
	}
	if env["ODEA_OFF"] == "1" {
		return ignore("ODEA_OFF=1")
	}
	if svc.Unsubscribed(sess) {
		return ignore("unsubscribed (odea off) for session " + contract.Prefix(sess, 20))
	}
	cwd := chain(data["cwd"])
	for _, k := range []string{"ZCODE_PROJECT_DIR", "CLAUDE_PROJECT_DIR"} {
		if cwd == "" {
			cwd = env[k]
		}
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	source := strings.TrimSpace(chain(data["source"]))
	if source == "" {
		source = "startup"
	}
	// Outside git the repository stays empty: the connector judges the folder's
	// own approval, like any repository for ZCode's repository list (D5).
	repo := machine.EffectiveRepository(cwd, env["ODEA_REPO"], machine.GitRoot)
	pid := pidZCode(m)
	if !repoAllowed(repo, cwd, pid, env, svc, errs) {
		return ignore("project " + repo + " outside ZCode projects on this machine (confirmed roots in the Machines view); " + cwd) // D5: NOTHING for the session
	}
	if pid == 0 {
		sayContext(output, []string{"Odea — ZCode process not found in hook shim ancestry: " +
			"session not declared. The session continues without Odea."})
		return ignore("ZCode process not found in shim ancestry")
	}
	mailbox := env["ZCODE_MESSAGE_ENABLED"] == "1" || env["ZCODE_MESSAGE_ENABLED"] == "true"
	sig := contract.Signal{Tool: "zcode", Key: sess, PID: pid, WithPID: true, Cwd: cwd, Source: source,
		Repository: repo, Inbox: mailbox, WithInbox: true}
	sig.Role = strings.Join(strings.Fields(env["ODEA_ROLE"]), " ")
	if liveWatch {
		sig.LiveWatch = true
	}
	resp := svc.Send(contract.SignalStart, sig, startTimeout, true)
	if resp == nil {
		sayContext(output, []string{unavailable(m)})
		return ignore("connector unreachable (" + m.LogHint() + ")")
	}
	if r := chain(resp["refusal"]); r != "" {
		ignore("refused by machine service (" + r + ")")
	}
	sayContext(output, []string{local.Response(resp).Output()})
	return 0
}

func readWatch(sess string) string {
	b, err := os.ReadFile(ZCodeWatchFile(sess))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// promptShim follows `reprise_invite`: short path first (files and locks, neither
// network nor git).
func promptShim(data map[string]any, env map[string]string, svc contract.ShimService, output, errs io.Writer, m contract.Machine) int {
	sess := sessionZCode(data, env, false)
	if sess == "" || strings.HasPrefix(sess, "sess_subagent") || env["ODEA_OFF"] == "1" || svc.Unsubscribed(sess) {
		return 0
	}
	cmd := readWatch(sess)
	watch := machine.LockHeld(ZCodeWatchLock(sess))
	switch {
	case cmd == "":
		return 0
	case !machine.LockHeld(ZCodeDelivererLock(sess)):
		d := map[string]any{}
		for k, v := range data {
			d[k] = v
		}
		d["source"] = PromptSource
		return welcomeShim(d, env, watch, svc, output, errs, m)
	case !watch:
		sayContext(output, []string{"Odea — your idle watch is not running: you are unreachable between turns. " +
			"Start it first in the background (Bash tool, run_in_background: true), " +
			"once:\n  " + cmd})
	}
	return 0
}

// shimStop follows `garde_fin_de_tour`: a session on Odea whose watch is not
// running has its turn end blocked once; when the watch is healthy (or absent),
// checks whether work was merged into the repository's main branch to ask the
// at-most-once repository question.
func shimStop(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer) int {
	if pyjson.Truthy(data["stop_hook_active"]) || pyjson.Truthy(data["stopHookActive"]) {
		return 0
	}
	sess := sessionZCode(data, env, false)
	if sess == "" || strings.HasPrefix(sess, "sess_subagent") || env["ODEA_OFF"] == "1" {
		return 0
	}
	cmd := readWatch(sess)
	if cmd != "" && !machine.LockHeld(ZCodeWatchLock(sess)) {
		shim.Say(output, pyjson.Dumps(pyjson.O("decision", "block", "reason",
			"Odea: your idle watch is not running, you are unreachable while idle. Restart it in the "+
				"background (Bash tool, run_in_background: true), then finish your turn:\n  "+cmd), -1))
		return 0
	}
	if svc != nil && !svc.Unsubscribed(sess) {
		resp := svc.Send(contract.SignalEndCheck, contract.Signal{Tool: "zcode", Key: sess}, 5*time.Second, false)
		if resp != nil && pyjson.Truthy(resp["ask"]) {
			if question := strings.TrimSpace(chain(resp["question"])); question != "" {
				shim.Say(output, pyjson.Dumps(pyjson.O("decision", "block", "reason", question), -1))
			}
		}
	}
	return 0
}
