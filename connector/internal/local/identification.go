package local

// Identification of the caller (formerly `agora_local.choisir`), and the
// guard "the signal comes from the session"
// (`agora_livraison.verifier_ascendance`), ported as they are.

import (
	"fmt"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// MaxAncestry: levels walked up from the command's process.
const MaxAncestry = 15

// LocalRefusal: a refusal from the connector itself. WhatToDo: "" for a
// delivery refusal (DeliveryRefusal, merged here: the two types were almost
// identical), which has none.
type LocalRefusal struct {
	Code, Why, WhatToDo string
}

func (e *LocalRefusal) Error() string { return e.Code + ": " + e.Why }

// Line: `refusal <code>: <why> → <what to do>`.
func (e *LocalRefusal) Line() string {
	return "refusal " + e.Code + ": " + e.Why + " → " + e.WhatToDo
}

// Identification: the session on whose behalf the command acts.
type Identification struct {
	SessionID int64
	Code      string // "": None
	Handle    string // "": None
	AgentType string // "": None
	Source    string // ascendance | variable | code
	Detail    string
	Notes     []string
}

// SessionName: `"code"`, otherwise `#<id>`.
func (i Identification) SessionName() string {
	if i.Code != "" {
		return "\"" + i.Code + "\""
	}
	return fmt.Sprintf("#%d", i.SessionID)
}

// Ancestry follows `ascendance`: the process and its ancestors, from the
// closest to the farthest, up to init (excluded). Without the `parent`
// primitive: the pid alone.
func Ancestry(m contract.Machine, pid int, levels int) []int {
	var out []int
	for pid > 1 && len(out) < levels {
		out = append(out, pid)
		p, err := m.Parent(pid)
		if err != nil {
			break
		}
		pid = p
	}
	return out
}

// ToolProcesses follows `processus_des_outils`: pid → (tool, key), the
// tool processes that carry a live session on this machine.
func ToolProcesses(tools []contract.Tool) map[int][2]string {
	out := map[int][2]string{}
	for _, a := range tools {
		s, ok := a.(contract.ProcessSessions)
		if !ok {
			continue
		}
		for pid, key := range s.ProcessSessions() {
			out[pid] = [2]string{a.Name(), key}
		}
	}
	return out
}

// UndeclaredRemedy: what an agent can do on its own to declare its session
// — replay the startup hook from its shell; "resume the conversation", the
// only remedy said before, is out of its reach. The session key is the
// tool's identification variable (contract.IdentificationHints), otherwise
// named to be filled in.
func UndeclaredRemedy(tool string, tools []contract.Tool) string {
	short, key := tool, "<session key>"
	if short == "" {
		short = "<tool>"
	}
	for _, o := range tools {
		if o.Name() != tool {
			continue
		}
		short = o.ShortName()
		if io, ok := o.(contract.IdentificationHints); ok {
			if v := io.IdentificationVariables(); len(v) > 0 {
				key = "$" + v[0]
			}
		}
	}
	return `declare it from this shell by replaying the startup hook: echo "{\"session_id\":\"` + key +
		`\"}" | odea shim ` + short + ` demarrer (outside an approved project the session is not declared: ` +
		`approve its folder in the Machines view; after odea off, odea on first); a shim that declares nothing says why ` +
		`in ~/.odea/logs/odea.log ("hook ignored: …")`
}

// NoSession: what to do, without a recognized session.
const NoSession = "odea -s <code> <command> (the code of your session is at the head of its " +
	"welcome sheet); without an Odea session, nothing to do"

func multiSessionTool(tool string, tools []contract.Tool) bool {
	for _, o := range tools {
		if o.Name() != tool {
			continue
		}
		p, ok := o.(contract.MultipleSessionsPerProcess)
		return ok && p.MultipleSessionsPerProcess()
	}
	return false
}

func toolVariable(tool string, tools []contract.Tool, indices map[string]string) string {
	if len(indices) == 0 {
		return ""
	}
	for _, o := range tools {
		if o.Name() != tool {
			continue
		}
		io, ok := o.(contract.IdentificationHints)
		if !ok {
			return ""
		}
		for _, v := range io.IdentificationVariables() {
			if val := indices[v]; val != "" {
				return val
			}
		}
		return ""
	}
	return ""
}

func sid(s *pyjson.Object) (int64, bool) {
	if _, b := s.Get("session_id").(bool); b {
		return 0, false
	}
	return pyjson.Int(s.Get("session_id"))
}

func designates(s *pyjson.Object, value string) bool {
	v := stripPy(value)
	if v == "" {
		return false
	}
	return v == pyjson.Str(s.Get("session_id")) || v == pyjson.Str(pyjson.Or(s.Get("code"), ""))
}

func newer(cands []*pyjson.Object) *pyjson.Object {
	best := cands[0]
	bn, _ := sid(best)
	for _, c := range cands[1:] {
		if n, _ := sid(c); n > bn {
			best, bn = c, n
		}
	}
	return best
}

func nameOf(s *pyjson.Object) string {
	if pyjson.Truthy(s.Get("code")) {
		return "\"" + pyjson.Str(s.Get("code")) + "\""
	}
	return "#" + pyjson.Str(s.Get("session_id"))
}

func identOf(s *pyjson.Object, source, detail string, notes []string) *Identification {
	n, _ := sid(s)
	code, _ := s.Get("code").(string)
	if s.Get("code") != nil && code == "" {
		code = pyjson.Str(s.Get("code"))
	}
	handle, _ := s.Get("handle").(string)
	if s.Get("handle") != nil && handle == "" {
		handle = pyjson.Str(s.Get("handle"))
	}
	at, _ := s.Get("agent_type").(string)
	return &Identification{SessionID: n, Code: code, Handle: handle, AgentType: at, Source: source, Detail: detail, Notes: notes}
}

// Pick follows `choisir` (pure): ancestry is authoritative; otherwise
// `-s`, the tool's key, then ODEA_SESSION_ID and ODEA_SESSION_CODE;
// otherwise refusal. `explicite`: "" for None. `tools`: for the variables
// specific to each tool (contract.IdentificationHints —
// CLAUDE_CODE_SESSION_ID, ZCODE_SESSION_ID…), tried in registry order,
// between `-s` and ODEA_SESSION_ID/CODE.
func Pick(asc []int, process map[int][2]string, sessions []*pyjson.Object,
	tools []contract.Tool, indices map[string]string, explicit string) (*Identification, error) {
	var opened []*pyjson.Object
	for _, s := range sessions {
		if s == nil {
			continue
		}
		if _, ok := sid(s); ok {
			opened = append(opened, s)
		}
	}
	filter := func(f func(*pyjson.Object) bool) []*pyjson.Object {
		var out []*pyjson.Object
		for _, s := range opened {
			if f(s) {
				out = append(out, s)
			}
		}
		return out
	}
	var found *pyjson.Object
	detail := ""
	for _, pid := range asc {
		if gate, ok := process[pid]; ok {
			tool, key := gate[0], gate[1]
			multi := multiSessionTool(tool, tools)
			// A multi-session process (zcode app-server) sets the exact
			// session key in the environment of each child shell
			// (ZCODE_SESSION_ID). When it is present, it prevails over the
			// key guessed by the shared engine (this prevents a sister
			// session in an autonomous wake-up, or an internal sub-agent,
			// from borrowing an identity).
			if multi {
				if v := toolVariable(tool, tools, indices); v != "" {
					key = v
				}
			}
			cands := filter(func(s *pyjson.Object) bool {
				return pyjson.Equal(s.Get("agent_type"), tool) && pyjson.Equal(s.Get("session_key"), key)
			})
			if len(cands) == 0 && !multi {
				cands = filter(func(s *pyjson.Object) bool {
					return pyjson.Equal(s.Get("agent_type"), tool) && pyjson.Equal(s.Get("pid"), int64(pid))
				})
			}
			if len(cands) == 0 {
				who := " " + tool
				if tool == "" {
					who = " of a tool"
				}
				return nil, &LocalRefusal{"undeclared_session",
					fmt.Sprintf("this shell belongs to a session%s (process %d) "+
						"that is not declared on Odea (ODEA_OFF, odea off, startup hook "+
						"ignored, or declaration failed)", who, pid),
					UndeclaredRemedy(tool, tools)}
			}
			found, detail = newer(cands), fmt.Sprintf("process %s %d", tool, pid)
			break
		}
		cands := filter(func(s *pyjson.Object) bool { return pyjson.Equal(s.Get("pid"), int64(pid)) })
		if len(cands) > 0 {
			found, detail = newer(cands), fmt.Sprintf("process %d declared by the session", pid)
			break
		}
	}
	if found != nil {
		var notes []string
		if explicit != "" && !designates(found, explicit) {
			notes = append(notes, "-s "+explicit+" ignored: this shell belongs to session "+nameOf(found))
		}
		for _, v := range []string{"ODEA_SESSION_ID", "ODEA_SESSION_CODE"} {
			if x := indices[v]; x != "" && !designates(found, x) {
				notes = append(notes, "variable "+v+"="+x+" stale, ignored")
				break
			}
		}
		return identOf(found, "ascendance", detail, notes), nil
	}
	type trial struct {
		source, value string
		test          func(*pyjson.Object) bool
	}
	trials := []trial{
		{"code", explicit, func(s *pyjson.Object) bool { return designates(s, explicit) }},
	}
	for _, o := range tools {
		io, ok := o.(contract.IdentificationHints)
		if !ok {
			continue
		}
		toolName := o.Name()
		for _, v := range io.IdentificationVariables() {
			v := v
			trials = append(trials, trial{"variable " + v, indices[v], func(s *pyjson.Object) bool {
				return pyjson.Equal(s.Get("agent_type"), toolName) && pyjson.Equal(s.Get("session_key"), indices[v])
			}})
		}
	}
	trials = append(trials,
		trial{"variable ODEA_SESSION_ID", indices["ODEA_SESSION_ID"], func(s *pyjson.Object) bool {
			return designates(s, indices["ODEA_SESSION_ID"])
		}},
		trial{"variable ODEA_SESSION_CODE", indices["ODEA_SESSION_CODE"], func(s *pyjson.Object) bool {
			return designates(s, indices["ODEA_SESSION_CODE"])
		}},
	)
	for _, e := range trials {
		if e.value == "" {
			continue
		}
		if cands := filter(e.test); len(cands) > 0 {
			s := newer(cands)
			if e.source == "code" {
				return identOf(s, "code", "-s", nil), nil
			}
			return identOf(s, "variable", e.source[len("variable "):], nil), nil
		}
		if e.source == "code" {
			return nil, &LocalRefusal{"unknown_session",
				"-s " + e.value + " does not designate any open session of this machine",
				"give the code or the number of its session (at the head of its welcome sheet)"}
		}
	}
	return nil, &LocalRefusal{"unknown_session",
		"this shell belongs to no Odea session of this machine (no session " +
			"process among its ancestors, no session variable)",
		NoSession}
}

// DeliveryRefusal: the connector does not take the session (code, why) — an
// alias of LocalRefusal (the two types, almost identical, are merged into a
// single family; WhatToDo stays "" for these refusals).
type DeliveryRefusal = LocalRefusal

// VerifyAncestry follows `verifier_ascendance`: does the signal come
// from the session? For a session with a process, its PID is REQUIRED
// (`aPID`) and must be in the ancestry of the socket peer (`peerPID`, 0:
// unknown); otherwise any local process of the user could hand over a
// session that is not its own. There is no "without pid" path.
//
// ZCode is no longer exempt: its hook shim passes the PID of the ZCode
// process of its ancestry (`zcode-cli`, or the `zcode.cjs` CLI), checked
// here as for Claude Code. A ZCode process carries several sessions: the PID
// bounds the process, the key designates the session.
func VerifyAncestry(tool string, pid int, aPID bool, peerPID int, m contract.Machine) error {
	if !aPID {
		return &DeliveryRefusal{Code: "outside_session", Why: "the signal does not carry the session's " +
			"process (pid): it can only come from its shim"}
	}
	if peerPID == 0 || m == nil {
		return &DeliveryRefusal{Code: "outside_session", Why: "unknown caller (no peer on the socket): " +
			"impossible to check that it comes from the session"}
	}
	for _, p := range Ancestry(m, peerPID, MaxAncestry) {
		if p == pid {
			return nil
		}
	}
	return &DeliveryRefusal{Code: "outside_session", Why: fmt.Sprintf("the signal does not come from the session "+
		"(process %d absent from the ancestry)", pid)}
}
