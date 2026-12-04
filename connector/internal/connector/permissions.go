package connector

// The long "permission" command of the local socket. A tool's hook shim
// (Claude Code: the PermissionRequest hook) passes there the permission the
// tool is waiting for; the service declares it to Agora (`PUT
// /api/v3/connector/permissions`), waits for the human's answer (`GET …/answer`, in
// slices of 25 s) until the deadline, and returns it to the hook shim. It
// never decides: without an answer from the human, it returns a response
// without `decision`.
//
// Closings: the hook shim gone before the answer (killed by Claude Code
// because the terminal answered) → `DELETE … reason=answered_elsewhere`; the
// deadline → `reason=expired`. Turned off on the Agora side (403
// `permission_answers_disabled`): the hook shim hands back control at once,
// and the service does not ask again before a minute.

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sync"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// Settings of the wait.
const (
	PermissionDecided    = 25 * time.Second // Agora's long wait, at most
	cutPermissionTTL     = time.Minute      // turned off: we do not ask again before
	permissionRetry      = 2 * time.Second  // silent Agora: we retry until the deadline
	permissionPUTTimeout = 15 * time.Second
	// PermissionSignal: the name of the long command.
	PermissionSignal = "permission"
)

// Permissions: the state of the long "permission" command.
type Permissions struct {
	// Call: a call to Agora with the machine's token.
	Call func(method, path string, body any, timeout time.Duration) (any, error)
	// Identifier: the Agora session (number, agent type) of process `pid`
	// (ancestry is authoritative, as for any `agora` command).
	Identifier func(pid int, aPID bool) (int64, string, error)
	Journal    func(string)
	Clock      func() time.Time
	Protocol   int

	mu        sync.Mutex
	truncated time.Time // until when Agora said the answer is turned off
}

func (p *Permissions) now() time.Time {
	if p.Clock != nil {
		return p.Clock()
	}
	return time.Now()
}

func (p *Permissions) journal(l string) {
	if p.Journal != nil {
		p.Journal(l)
	}
}

func (p *Permissions) rep(r map[string]any) *pyjson.Object {
	o := pyjson.O("v", p.Protocol, "code", 0, "output", "", "notes", []any{})
	for _, k := range []string{"decision", "reason", "input_sha256", "state"} {
		if v, ok := r[k]; ok && v != nil {
			o.Set(k, v)
		}
	}
	return o
}

// wireOptions: the choices the hook shim offers, in the server's words.
func wireOptions(v any) any {
	l, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, len(l))
	for i, x := range l {
		out[i] = words.Wire(words.PermissionDecision, x)
	}
	return out
}

func refusalCode(err error) (int, string) {
	var rf *api.Refusal
	if errors.As(err, &rf) {
		return rf.Code, rf.ErrorName
	}
	return 0, ""
}

// Long: the long command, for local.Server.LongSlots.
func (p *Permissions) Long() local.LongCommand {
	return func(req map[string]any, pid int, aPID bool, c net.Conn) *pyjson.Object {
		return p.handle(req, pid, aPID, c)
	}
}

func (p *Permissions) handle(req map[string]any, pid int, aPID bool, c net.Conn) *pyjson.Object {
	nothing := p.rep(nil)
	sig, _ := req["signal"].(map[string]any)
	if sig == nil {
		return nothing
	}
	did := pyjson.Str(pyjson.Or(sig["request_id"], ""))
	deadline, err := time.Parse(time.RFC3339Nano, pyjson.Str(pyjson.Or(sig["expires_on"], "")))
	if did == "" || err != nil {
		return nothing
	}
	p.mu.Lock()
	truncated := p.now().Before(p.truncated)
	p.mu.Unlock()
	if truncated {
		return nothing
	}
	sid, tool, err := p.Identifier(pid, aPID)
	if err != nil || sid == 0 {
		p.journal(fmt.Sprintf("permission %s not relayed: session not identified (%v)", did, err))
		return nothing
	}
	if o := pyjson.Str(pyjson.Or(sig["tool"], "")); o != "" && tool != "" && o != tool {
		p.journal(fmt.Sprintf("permission %s not relayed: tool %s, session %d belongs to %s", did, o, sid, tool))
		return nothing
	}
	body := map[string]any{"session_id": sid, "request_id": did, "type": "tool",
		"tool": sig["tool_name"], "input": sig["input"], "input_truncated": pyjson.Truthy(sig["input_truncated"]),
		"input_sha256": sig["input_sha256"], "options": wireOptions(sig["options"]), "since": sig["since"],
		"expires_on": sig["expires_on"]}
	if _, err := p.Call("PUT", "/api/v3/connector/permissions", body, permissionPUTTimeout); err != nil {
		if code, e := refusalCode(err); code == 403 && e == "permission_answers_disabled" {
			p.mu.Lock()
			p.truncated = p.now().Add(cutPermissionTTL)
			p.mu.Unlock()
			return nothing
		}
		p.journal(fmt.Sprintf("permission %s for session %d not declared: %v", did, sid, err))
		return nothing
	}
	p.journal(fmt.Sprintf("permission %s for session %d declared to Agora", did, sid))
	partie := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, c); close(partie) }()
	path := "/api/v3/connector/permissions/" + url.PathEscape(did)
	remove := func(reason string) {
		if _, err := p.Call("DELETE", path+"?reason="+reason, nil, permissionPUTTimeout); err != nil {
			p.journal(fmt.Sprintf("permission %s: withdrawal (%s) not reported to Agora: %v", did, reason, err))
		}
	}
	type res struct {
		v   any
		err error
	}
	for {
		rest := deadline.Sub(p.now())
		if rest <= 0 {
			remove("expired")
			p.journal(fmt.Sprintf("permission %s: timed out, returning control to terminal", did))
			return nothing
		}
		decided := PermissionDecided
		if rest < decided {
			decided = rest
		}
		ch := make(chan res, 1)
		go func(t time.Duration) {
			v, err := p.Call("GET", fmt.Sprintf("%s/answer?wait=%d", path, int(t.Seconds())), nil, t+10*time.Second)
			ch <- res{v, err}
		}(decided)
		select {
		case <-partie:
			remove("answered_elsewhere")
			p.journal(fmt.Sprintf("permission %s: answered in terminal", did))
			return nil
		case r := <-ch:
			if r.err != nil {
				if code, _ := refusalCode(r.err); code == 404 || code == 403 {
					return nothing
				}
				select { // silent Agora: we retry, the hook shim is still waited for
				case <-partie:
					remove("answered_elsewhere")
					return nil
				case <-time.After(permissionRetry):
				}
				continue
			}
			o, _ := r.v.(map[string]any)
			if o == nil {
				if po := pyjson.Obj(r.v); po != nil {
					o = map[string]any{}
					for _, k := range po.Keys() {
						o[k] = po.Get(k)
					}
				}
			}
			switch pyjson.Str(pyjson.Or(o["state"], "")) {
			case "open":
				continue
			case "allowed", "denied":
				p.journal(fmt.Sprintf("permission %s : %s par l'humain dans Agora", did,
					pyjson.Str(words.Local(words.PermissionState, o["state"]))))
				return p.rep(o)
			default:
				return p.rep(map[string]any{"state": o["state"]})
			}
		}
	}
}
