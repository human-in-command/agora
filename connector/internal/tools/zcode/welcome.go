package zcode

// The welcome specific to ZCode (formerly `accueil` of the ZCode hook, then
// `livraison.demarrerZCode`): what `agora-hook-zcode` did itself over HTTP with
// the token, done by the service with the machine token (design §3.2; the hook
// shim no longer reads any token). Moved behind contract.CustomWelcome:
// `delivery.Welcome.Start` no longer has any `if outil == "zcode"` branch.
// The adapter no longer imports `delivery` at all: what it receives from the
// generic welcome goes through contract.WelcomeContext (typed, injected), what it
// reads from the deliverer through contract.DelivererWelcome.
//
// ZCode has the `agora` command; it receives the `commande` welcome sheet of all
// tools (contract.WelcomeContext.WelcomeSheetPath), its pushed messages carry the
// `commande` footer. The `curl` block (the machine token, which the welcome sheet
// no longer names) and the conduct reminder on one wake-up in 50 are gone: the
// welcome sheet carries the rules.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// PromptSource: the welcome redone by the prompt hook shim, specific to ZCode
// (moved from `delivery`: nothing else read it).
const PromptSource = "invite"

// Adapter: contract.AdapterName.
func (*ZCode) Adapter() string { return "zcode-boite" }

// ValidSource: contract.ExtraSource — the welcome redone by the prompt
// hook shim.
func (*ZCode) ValidSource(source string) bool { return source == PromptSource }

// IdentificationVariables: contract.IdentificationHints.
func (*ZCode) IdentificationVariables() []string { return []string{"ZCODE_SESSION_ID"} }

// IsZCode: the command line of a ZCode process (the `zcode.cjs` CLI, or the
// application's `zcode-cli` process, which renames its title).
func IsZCode(argv []string) bool {
	if len(argv) > 0 && strings.TrimSpace(argv[0]) == "zcode-cli" {
		return true
	}
	for _, x := range argv {
		if filepath.Base(x) == "zcode.cjs" {
			return true
		}
	}
	return false
}

// IsProcess: contract.ChecksProcess.
func (*ZCode) IsProcess(argv []string) bool { return IsZCode(argv) }

// watchCommand: the idle watch command of a ZCode session (local: without URL
// or token, it only talks to the service).
func watchCommand(binary, sess string, sid int64) string {
	return joinPath([]string{binary, "attendre", "--session", sess, "--agora-session", fmt.Sprint(sid)})
}

// watchLine follows `veille_ligne`: the idle watch instruction (and the command
// written to its file, which the prompt and end-of-turn hook shims re-read).
func watchLine(binary, sess string, sid int64, mailbox bool) string {
	if !mailbox {
		return "DEGRADED wake-up: ZCODE_MESSAGE_ENABLED is not set in ZCode's " +
			"environment — the mailbox is ignored; read your threads yourself " +
			"(fix the ~/.local/bin/zcode launcher)."
	}
	cmd := watchCommand(binary, sess, sid)
	f := ZCodeWatchFile(sess)
	if os.MkdirAll(filepath.Dir(f), 0o700) == nil {
		_ = os.WriteFile(f, []byte(cmd+"\n"), 0o644)
	}
	return "Idle watch — DO THIS NOW, once: start in the background " +
		"(Bash tool, run_in_background: true) the command\n" +
		"  " + cmd + "\n" +
		"During a turn, Agora messages arrive on their own (mailbox). " +
		"While idle, this watch delivers them by exiting: restart it " +
		"first the same way, then read them and reply in the thread. While it " +
		"is running, Agora shows you as \"listening\"; otherwise \"unreachable\"."
}

func refusalText(code int, rf *api.Refusal) string {
	if rf == nil {
		return fmt.Sprintf("HTTP %d:", code)
	}
	return strings.TrimSpace(rf.ErrorName + ": " + strings.TrimSpace(rf.Why()) + " " + strings.TrimSpace(rf.WhatToDo()))
}

// StartWelcome: contract.CustomWelcome — the welcome of a ZCode session
// (formerly `accueil` of the ZCode hook), declaration and welcome sheet through
// the service. The hook shim has already filtered (subagent, AGORA_OFF,
// unsubscribe, repository off the list). `a`: typed (contract.WelcomeContext) — no
// more unchecked assertion to `*delivery.Welcome`.
func (z *ZCode) StartWelcome(a contract.WelcomeContext, sig contract.Signal, peerPID int, aPID bool, liveWatch bool) contract.RenderedWelcome {
	quietTime := func(l string) contract.RenderedWelcome {
		return contract.RenderedWelcome{Code: 0, Served: false, Output: "Agora — " + l + " The session continues without Agora."}
	}
	repo := machine.EffectiveRepository(sig.Cwd, sig.Repository, a.RootOf)
	sess, source := sig.Key, sig.Source
	if lc := z.launchedByKey(sess); lc != nil {
		z.lmu.Lock()
		if sig.Role == "" {
			// A held conversation lives in the shared engine of its repository, whose
			// environment carries no AGORA_ROLE (an engine serves several conversations): its
			// role is that of its spawn.
			sig.Role = strings.Join(strings.Fields(lc.Role), " ")
		}
		// its spawn too — Agora attaches it at declaration, its welcome sheet states its
		// origin.
		sig.Action = lc.Action
		z.lmu.Unlock()
	}
	r, err := a.Declare(sig, repo, false)
	if err != nil {
		var rf *api.Refusal
		if errors.As(err, &rf) {
			return quietTime(fmt.Sprintf("declaration refused by %s (%s).", a.AgoraAddress(), refusalText(rf.Code, rf)))
		}
		return quietTime(fmt.Sprintf("unreachable (%s: %s).", a.AgoraAddress(), err))
	}
	ro := pyjson.Obj(r)
	sid, ok := pyjson.Int(ro.Get("session_id"))
	if !ok {
		return quietTime(fmt.Sprintf("unexpected response from %s on declaration.", a.AgoraAddress()))
	}
	ident := pyjson.Obj(pyjson.Or(ro.Get("identity"), pyjson.New()))
	code, role := pyjson.Str(pyjson.Or(ro.Get("code"), "")), pyjson.Str(pyjson.Or(ro.Get("role"), ""))
	name := pyjson.Str(pyjson.Or(ident.Get("name"), ""))
	// the welcome in three parts — what precedes the welcome sheet, the welcome sheet
	// (or the resume text), what follows it — so that BoundWelcome replaces the
	// welcome sheet alone if the whole exceeds ZCode's ceiling. The connector's
	// identity line only precedes what is not a welcome sheet (refusal, resume); the
	// welcome sheet carries the server's.
	before := unsetRoles(a, ro, sid)
	var sheet string
	received := false
	switch source {
	case "startup":
		r, err := a.Do("GET", a.WelcomeSheetPath(sid, source), nil, 10*time.Second, sid)
		var rf *api.Refusal
		switch {
		case err == nil:
			sheet = strings.TrimRight(pyjson.Str(pyjson.Or(pyjson.Obj(pyjson.Or(r, pyjson.New())).Get("text"), "")), "\n")
			received = sheet != ""
		case errors.As(err, &rf):
			sheet = fmt.Sprintf("welcome sheet refused (%s): GET /api/v3/sessions/%d/welcome.", refusalText(rf.Code, rf), sid)
		default:
			sheet = fmt.Sprintf("welcome sheet refused (%s): GET /api/v3/sessions/%d/welcome.", refusalText(0, nil), sid)
		}
	case PromptSource:
		sheet = "Conversation resumed — its Agora deliverer (the connector) " +
			"was no longer holding it, it is handed back to it; welcome sheet: " +
			fmt.Sprintf("GET /api/v3/sessions/%d/welcome.", sid)
	default:
		sheet = fmt.Sprintf("Resumed (%s) — welcome sheet omitted (served at startup "+
			"only): GET /api/v3/sessions/%d/welcome.", source, sid)
	}
	identity := a.IdentityLine(ident, sid, code, role)
	if !received {
		before = append([]string{identity}, before...)
	}
	// the "Réveil" line of all tools (WakeupLines), and the permissions one if the
	// mode is known.
	var lines []string
	mailbox := sig.Inbox
	served := false
	deliverer := a.DelivererOf()
	switch {
	case name == "":
		lines = append(lines, a.WakeupLines(sig, sid, false, "identity name not returned by Agora")...)
	case deliverer == nil:
		lines = append(lines, a.WakeupLines(sig, sid, false, "delivery disabled on this machine")...)
	default:
		// `Access: "commande"` — the footer of pushed messages says `agora ecrire`, not
		// the headers of a token nothing names any more.
		s, err := a.ValidateSignal(contract.Signal{Tool: "zcode", SessionID: sid, WithSessionID: true, Key: sess,
			PID: sig.PID, WithPID: sig.WithPID, Name: name, Repository: repo, Cwd: sig.Cwd, Inbox: mailbox, WithInbox: true,
			Access: "commande"})
		if err == nil {
			_, err = deliverer.ServeSignal(s, peerPID, aPID, false)
		}
		var rl *local.DeliveryRefusal
		switch {
		case err == nil:
			// Already served or just handed over: delivered.
			served = true
			lines = append(lines, a.WakeupLines(sig, sid, true, "")...)
		case errors.As(err, &rl):
			a.Record(fmt.Sprintf("session %d not delivered: %s (%s)", sid, rl.Code, rl.Why))
			lines = append(lines, a.WakeupLines(sig, sid, false, "connector refused ("+rl.Code+")")...)
		default:
			lines = append(lines, a.WakeupLines(sig, sid, false, "connector refused")...)
		}
	}
	var watchLineText string
	if served && z.WokenByConnector(sess) {
		// conversation spawned by the connector: it restarts it itself (zcode --resume),
		// no watch (it cost one request per turn). The watch command file is removed: the
		// prompt and end-of-turn hook shims no longer ask for it.
		_ = os.Remove(ZCodeWatchFile(sess))
		watchLineText = "No watch to start: the machine's connector resumes this " +
			"conversation (zcode --resume) when a message arrives."
	} else {
		watchLineText = watchLine(a.BinaryPath(), sess, sid, mailbox)
		if liveWatch {
			watchLineText = "Idle watch: already running." // the command file, written again
		}
	}
	lines = append(lines, watchLineText)
	output, short := a.BoundWelcome("zcode", source, sid, identity, before, sheet, lines)
	return contract.RenderedWelcome{Code: 0, Output: output, SessionID: sid, WithSessionID: true, Served: served, Short: short}
}

// unsetRoles: the roles announced at declaration that the server did not set
// (the `ignored` block of the response: a role already carried by an open session
// of the same agent is not applied, and the declaration does not fail for all
// that). The observed case: a session spawned to replace its predecessor
// announces the same role, the predecessor is still open, the role is refused —
// the session was born without a role and NOTHING said so, neither in the log nor
// in the welcome sheet. Each role not set: one line in the service log, one line in
// the welcome sheet (who carries it, what frees it).
func unsetRoles(a contract.WelcomeContext, ro *pyjson.Object, sid int64) []string {
	var lines []string
	for _, x := range pyjson.List(ro.Get("ignored")) {
		o := pyjson.Obj(x)
		if o == nil || pyjson.Str(o.Get("field")) != "role" {
			continue
		}
		notice := pyjson.Str(o.Get("announced"))
		if notice == "" {
			notice = "empty"
		}
		h := pyjson.Obj(o.Get("held_by"))
		who, logged := "another open session", false
		if h != nil {
			if hs, ok := pyjson.Int(h.Get("session_id")); ok {
				who = fmt.Sprintf("session %d \"%s\"", hs, pyjson.Str(h.Get("role")))
				a.Record(fmt.Sprintf("session %d: role %q not set at declaration "+
					"(already held by session %d %q)", sid, notice, hs, pyjson.Str(h.Get("role"))))
				logged = true
			}
		}
		if !logged {
			a.Record(fmt.Sprintf("session %d: role %q not set at declaration (already taken)", sid, notice))
		}
		lines = append(lines, "Role \""+notice+"\" not set on declaration: already held by "+who+
			". It transfers on handoff of that session; otherwise pick another once it "+
			fmt.Sprintf("becomes free: PATCH /api/v3/sessions/%d with {\"role\": \"…\"}.", sid))
	}
	return lines
}
