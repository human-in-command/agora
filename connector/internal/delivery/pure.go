// Reading the raw signal sent by a hook shim, and formatting: pure
// functions.
package delivery

import (
	"fmt"
	"path/filepath"
	"strings"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

func dans(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ReadWelcome follows `lire_accueil`: the `start` or `pause` signal of a
// hook shim, validated. The PID is required (then checked against the
// caller's ancestry); the messaging token is never returned. ZCode: the key
// is a `sess_…`, and the PID that of the hook shim's ZCode process.
func (a *Welcome) ReadWelcome(raw any) (contract.Signal, error) {
	var zero contract.Signal
	m := contract.Renamed(asMap(raw), contract.LegacySignalKeys)
	if m == nil {
		return zero, refusal("unreadable_signal", "a JSON object is expected")
	}
	tool, _ := m["tool"].(string)
	o := a.tool(tool)
	if o == nil {
		return zero, refusal("unknown_tool", "only the shims of Claude Code and ZCode send this signal")
	}
	key, ok := m["key"].(string)
	if !ok || !reKey.MatchString(key) {
		return zero, refusal("unreadable_signal", "session key missing or unreadable")
	}
	_, isBool := m["pid"].(bool)
	p, ok := pyjson.Int(m["pid"])
	if !ok || isBool || p <= 1 {
		return zero, refusal("outside_session", "the signal does not carry the session's "+
			"process (pid): it can only come from its shim")
	}
	cwd, ok := m["cwd"].(string)
	if !ok || cwd == "" {
		return zero, refusal("unreadable_signal", "session folder (cwd) missing")
	}
	s := contract.Signal{Tool: tool, Key: key, PID: int(p), WithPID: true, Cwd: cwd}
	texts := map[string]*string{"mode": &s.Mode, "source": &s.Source, "socket": &s.Socket,
		"token": &s.Token, "repository": &s.Repository, "role": &s.Role, "shell": &s.Shell}
	for _, k := range []string{"mode", "source", "socket", "token", "repository", "role", "shell"} {
		if v, ok := m[k]; ok && v != nil {
			sv, ok := v.(string)
			if !ok {
				return zero, refusal("unreadable_signal", k+": a text is expected")
			}
			*texts[k] = sv
		}
	}
	if b, ok := m["mailbox"]; ok {
		if bb, ok := b.(bool); ok {
			s.Inbox, s.WithInbox = bb, true
		} // otherwise ignored: same effect as the former delete of the key
	}
	if bv, ok := m["live_watch"].(bool); ok {
		s.LiveWatch = bv
	}
	// the spawn the session is born from, and the Claude Code job from which
	// the hook shim draws it (the adapter reads it, FixSignal).
	s.Action = actionOf(m["action"])
	if j, ok := m["job"].(string); ok {
		s.Job = j
	}
	if !dans(permissionModes, s.Mode) {
		s.Mode = ""
	}
	valid := dans(Sources, s.Source)
	if !valid {
		if sv, ok := o.(contract.ExtraSource); ok {
			valid = sv.ValidSource(s.Source)
		}
	}
	if !valid {
		s.Source = "startup"
	}
	role := strings.Join(strings.Fields(s.Role), " ")
	if r := []rune(role); len(r) > 80 {
		role = string(r[:80])
	}
	s.Role = role
	return s, nil
}

// ModeClass follows `classe_de_mode`: `bypass` / `prompting`, or ""
// (None).
func ModeClass(mode string) string {
	if !dans(permissionModes, mode) {
		return ""
	}
	if mode == "bypassPermissions" {
		return "bypass"
	}
	return "prompting"
}

// GitRoot, RepositoryOf: moved to `machine` (machine.GitRoot,
// machine.EffectiveRepository) — pure functions without a dependency on the core,
// which the ZCode adapter needs too; `machine` is the leaf package both
// already import.

// DeclarationBody follows `corps_declaration`: the body of `POST
// /api/v3/sessions` for a hook shim session. `o`: the tool's adapter (its
// adapter name and its own fields are optional capabilities,
// contract.AdapterName and contract.DeclarationFields — ZCode: the
// `zcode-boite` adapter, and never a pid, one ZCode process carries several
// sessions: it does not designate its own, as the ZCode hook declared it).
func DeclarationBody(sig contract.Signal, repo string, system contract.System, pause bool, o contract.Tool) *pyjson.Object {
	tool := sig.Tool
	adapter := tool
	if na, ok := o.(contract.AdapterName); ok {
		adapter = na.Adapter()
	}
	body := pyjson.O("agent_type", tool, "repo", repo, "adapter", adapter, "cwd", sig.Cwd,
		"push_paused", pause, "session_key", sig.Key)
	if pause {
		return body
	}
	if cd, ok := o.(contract.DeclarationFields); ok {
		ch := cd.AddFields(sig)
		if ch.PID > 0 {
			body.Set("pid", ch.PID)
		}
		sy := machine.SystemView(system)
		if ch.Shell != "" {
			sy.Set("shell", ch.Shell)
		}
		if sy.Len() > 0 {
			body.Set("system", sy)
		}
	}
	if r := sig.Role; r != "" {
		body.Set("role", r)
	}
	// the spawn the session is born from — Agora attaches it as soon as it
	// is declared, its welcome sheet says its birth.
	if sig.Action > 0 {
		body.Set("action", sig.Action)
	}
	if rem := machine.NormalizeRemote(sig.Remote); rem != "" {
		body.Set("remote", rem)
	}
	if root := strings.TrimSpace(sig.RepoRoot); root != "" && filepath.Clean(root) != filepath.Clean(sig.Cwd) {
		body.Set("repo_root", root)
	}
	return body
}

// IdentityLine follows `ligne_identite`. The displayed label of the tool
// ("Claude Code", "ZCode"…) comes from its adapter (Label()), looked up in
// the welcome's registry; "?" or the raw name if unknown locally (for
// example the identity comes from Agora, not from this machine).
func (a *Welcome) IdentityLine(ident *pyjson.Object, sid int64, code, role string) string {
	repo := pyjson.Str(pyjson.Or(ident.Get("repo"), "none"))
	at := ident.Get("agent_type")
	tool := pyjson.Str(pyjson.Or(at, "?"))
	if at != nil {
		if o := a.tool(pyjson.Str(at)); o != nil {
			tool = o.Label()
		}
	}
	handle := "?"
	if ident.Has("handle") {
		handle = pyjson.Str(ident.Get("handle"))
	}
	var sess, end string
	if code != "" {
		sess = "session \"" + code + "\""
		if role != "" {
			sess += " · " + role
		}
		end = fmt.Sprintf(" (#%d, handle %s)", sid, handle)
	} else {
		sess, end = fmt.Sprintf("session #%d", sid), " (handle "+handle+")"
	}
	machine := "?"
	if ident.Has("machine") {
		machine = pyjson.Str(ident.Get("machine"))
	}
	if repo == "aucun" || repo == "none" {
		repo = "no repository"
	}
	return "Agora — " + machine + " › " + repo + " › " + tool + " · " + sess + end
}

// WelcomeSheetPath follows `chemin_fiche`: full at startup only, short otherwise.
func WelcomeSheetPath(sid int64, source string) string {
	return welcomeSheetPath(sid, source != "startup")
}

// welcomeSheetPath: the path of the welcome sheet of all tools
// (`access=command`), full or short — the short one is also asked again when
// the full one exceeds the tool's cap (BoundWelcome, served.go).
func welcomeSheetPath(sid int64, short bool) string {
	c := ""
	if short {
		c = "&short=true"
	}
	return fmt.Sprintf("/api/v3/sessions/%d/welcome?format=json&access=command%s", sid, c)
}

// RefusalText follows `texte_refus`.
func RefusalText(e *api.Refusal) string {
	var parts []string
	for _, x := range []string{e.ErrorName + ":", strings.TrimSpace(e.Why()), strings.TrimSpace(e.WhatToDo())} {
		if x != "" {
			parts = append(parts, x)
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}
