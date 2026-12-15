package connector

// The final usage flush (#675): before the connector stops a session's
// process (an agora/session.terminate action — handoff, hibernation or plain
// terminate), it says the session's tokens one last time. Without it, the
// last turn is lost: the adapter totals it in memory, and the periodic
// activity round has not said it yet (ActivityToSend's cadence) when
// Terminate marks the conversation ended. Every call is bounded and every
// failure only logged: the stop itself must never wait on the flush.

import (
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// FlushUsageS bounds each call of the final flush (the sessions lookup and
// the activity send): the stop of the process is never delayed beyond that.
const FlushUsageS = 4 * time.Second

// flushTarget (pure): the session a terminate action names, as its key and
// its server id (nil when the action does not carry one). ok false: the
// action names no session (a terminate by job only), nothing to flush.
func flushTarget(p *pyjson.Object) (key string, sid any, ok bool) {
	key, _ = p.Get("session_key").(string)
	if key == "" {
		return "", nil, false
	}
	if n, found := pyjson.Int(p.Get("session_id")); found {
		sid = n
	}
	return key, sid, true
}

// sessionIDOfKey (pure): the server id of the session held by `key`, among
// the sessions Odea serves on this machine.
func sessionIDOfKey(sessions []*pyjson.Object, key string) (int64, bool) {
	if key == "" {
		return 0, false
	}
	for _, o := range sessions {
		if k, _ := o.Get("session_key").(string); k != key {
			continue
		}
		if n, found := pyjson.Int(o.Get("session_id")); found {
			return n, true
		}
	}
	return 0, false
}

// FlushSessionUsage: the last best-effort usage reading of a session, sent
// through the activity route just before its process is stopped. It reuses
// the reading of the sessions round (readActivity) and the activity route,
// forcing the send: the cadence of the round no longer applies to a session
// about to disappear. A missing session, a tool that does not read tokens or
// a failed call is logged and forgotten — never an error for the caller.
func (c *Connector) FlushSessionUsage(name, key string, sid any) {
	if key == "" {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			c.Journal(fmt.Sprintf("final usage flush of %s %s: panic %v", name, key, r))
		}
	}()
	o := c.tool(name)
	if o == nil || !contract.Contains(c.ServedTools(), name) {
		return
	}
	s, no := o.LocalSession(contract.SessionRef{SessionKey: key, AgentType: name})
	if no != nil || s == nil {
		return
	}
	// the activity route keys on the server's session id; the terminate
	// action does not always carry it, so it is read back from the served
	// sessions (bounded like the rest of the flush).
	if sid == nil {
		r, err := c.Call("GET", "/api/v3/connector/sessions", nil, FlushUsageS, 0)
		if err != nil {
			c.Journal(fmt.Sprintf("final usage flush of %s %s: sessions unreadable: %v", name, key, err))
			return
		}
		n, found := sessionIDOfKey(servedSessions(r), key)
		if !found {
			c.Journal(fmt.Sprintf("final usage flush of %s %s: session not served by Odea", name, key))
			return
		}
		sid = n
	}
	states := contract.CapabilitiesOf(o, contract.LevelTool, contract.ScopeSession, s)
	a, err := readActivity(o, s, states, sid)
	if err != nil {
		c.Journal(fmt.Sprintf("final usage flush of %s %s: unreadable: %v", name, key, err))
		return
	}
	if a == nil || a.Tokens == nil {
		return // no tokens to say (capability absent or nothing counted)
	}
	if _, err := c.Call("PUT", "/api/v3/connector/activity", pyjson.O("sessions", []any{a.View()}), FlushUsageS, 0); err != nil {
		c.Journal(fmt.Sprintf("final usage flush of %s %s: unsent: %v", name, key, err))
	}
}

// servedSessions: the sessions of a GET /api/v3/connector/sessions answer
// (the same filter as ReadSessions).
func servedSessions(r any) []*pyjson.Object {
	var out []*pyjson.Object
	for _, x := range pyjson.List(pyjson.Obj(r).Get("sessions")) {
		if o := pyjson.Obj(x); o != nil && o.Has("session_id") {
			out = append(out, o)
		}
	}
	return out
}

// terminateAfterFlush stops a spawned session's process once its final usage
// has been said (#675): after Terminate the conversation is ended and the
// periodic round will not say the last turn's tokens.
func (c *Connector) terminateAfterFlush(name string, t contract.Terminates, p, oc *pyjson.Object) (string, error) {
	if key, sid, ok := flushTarget(p); ok {
		c.FlushSessionUsage(name, key, sid)
	}
	return t.Terminate(map[string]any{"job": p.Get("job"), "binaire": oc.Get("binaire"),
		"session_key": p.Get("session_key"), "sans_session": p.Get("without_session")})
}
