package delivery

// `agora off` on the service side (formerly `agora-off`): the session is no
// longer delivered to (without dropping anything in it), then it is detached
// at Agora. The unsubscription mark (one per session key, which the hook
// shim reads at startup) is set by the command itself, which needs nobody to
// write it; `agora on` erases it, without the service.

import (
	"errors"
	"fmt"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// Unsubscription: what `off` needs.
type Unsubscription struct {
	Call       Call
	Deliverer  *Deliverer // nil: delivery turned off
	Welcome    *Welcome
	Sessions   func() ([]*pyjson.Object, error)
	Identifier func(pid int, aPID bool, indices map[string]string, explicit string) (*local.Identification, error)
	Journal    func(string)
}

func (d *Unsubscription) journal(m string) {
	if d.Journal != nil {
		d.Journal(m)
	}
}

// Off: the `off` signal, `{session_id?, session_key?, hints?}`. Returns
// `{code, output, delivery, detachment, session_key}` (the lines to print,
// in order: delivery, mark, detachment).
func (d *Unsubscription) Off(raw any, pid int, aPID bool) (*pyjson.Object, error) {
	m := asMap(raw)
	if m == nil {
		m = map[string]any{}
	}
	refusal := func(line string) *pyjson.Object { return pyjson.O("code", 1, "output", line) }
	key, _ := m["session_key"].(string)
	var sid int64
	switch {
	case m["session_id"] != nil:
		n, ok := pyjson.Int(m["session_id"])
		if !ok {
			return pyjson.O("code", 2, "output", "usage: --session-id <n> (an Agora session number)"), nil
		}
		sessions, err := d.Sessions()
		if err != nil {
			return refusal("refusal agora_unreachable: " + err.Error() + " → retry in a minute"), nil
		}
		for _, s := range sessions {
			if v, ok := pyjson.Int(s.Get("session_id")); ok && v == n {
				sid = n
				if k, ok := s.Get("session_key").(string); ok {
					key = k
				}
			}
		}
		if sid == 0 {
			return refusal(fmt.Sprintf("refusal unknown_session: session %d is not an open session on this machine", n)), nil
		}
	case key != "":
		sessions, err := d.Sessions()
		if err != nil {
			return refusal("refusal agora_unreachable: " + err.Error() + " → retry in a minute"), nil
		}
		for _, s := range sessions {
			if pyjson.Equal(s.Get("session_key"), key) {
				if v, ok := pyjson.Int(s.Get("session_id")); ok && v > sid {
					sid = v
				}
			}
		}
	default:
		indices := map[string]string{}
		if im := asMap(m["hints"]); im != nil {
			for k, v := range im {
				if s, ok := v.(string); ok && s != "" {
					indices[k] = s
				}
			}
		}
		id, err := d.Identifier(pid, aPID, indices, "")
		if err != nil {
			var rl *local.LocalRefusal
			if errors.As(err, &rl) {
				return refusal(rl.Line()), nil
			}
			return refusal("refusal agora_unreachable: " + err.Error() + " → retry in a minute"), nil
		}
		sid = id.SessionID
		sessions, _ := d.Sessions()
		for _, s := range sessions {
			if v, ok := pyjson.Int(s.Get("session_id")); ok && v == sid {
				key, _ = s.Get("session_key").(string)
			}
		}
	}
	rep := pyjson.O("code", 0, "output", "", "delivery", "", "detachment", "", "session_key", key)
	if sid == 0 {
		rep.Set("delivery", "no open session for key "+key+": nothing to detach.")
		return rep, nil
	}
	if d.Deliverer != nil && d.Deliverer.Drop(sid, "unsubscribed (agora off)") {
		rep.Set("delivery", fmt.Sprintf("delivery stopped for session %d (nothing was dropped off).", sid))
	} else {
		rep.Set("delivery", fmt.Sprintf("session %d was not delivered by this machine.", sid))
	}
	if d.Welcome != nil {
		if ask, question := d.Welcome.EndCheckForSession(sid, key); ask && question != "" {
			rep.Set("repository_question", question)
		}
		if key != "" {
			d.Welcome.forget(key)
		}
		d.Welcome.forgetBaseline(sid, key)
	}
	_, err := d.Call("DELETE", fmt.Sprintf("/api/v3/sessions/%d", sid), pyjson.O("reason", "unsubscribed (agora off)"),
		5*time.Second, sid)
	var rf *api.Refusal
	switch {
	case err == nil:
		rep.Set("detachment", fmt.Sprintf("Agora session %d detached: no more wake-ups for it.", sid))
	case errors.As(err, &rf) && rf.Code == 409 && rf.ErrorName == "session_ended":
		end := pyjson.Str(pyjson.Or(words.Wire(words.EndReason, rf.Body["end_reason"]), "?"))
		rep.Set("detachment", fmt.Sprintf("Agora session %d already closed (%s): nothing to do.", sid, end))
	case errors.As(err, &rf):
		rep.Set("code", 1)
		rep.Set("detachment", fmt.Sprintf("detachment of session %d refused (%s).", sid, RefusalText(rf)))
	default:
		rep.Set("code", 1)
		rep.Set("detachment", fmt.Sprintf("Agora unreachable (%s); delivery is stopped, but "+
			"session %d remains declared — run agora off again when Agora is back.", err, sid))
	}
	d.journal(fmt.Sprintf("session %d: unsubscribed (agora off)", sid))
	return rep, nil
}

// forget: a pending declaration of this key is no longer to be made.
func (a *Welcome) forget(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var rest []*waiting
	for _, x := range a.pending {
		if x.sig.Key != key {
			rest = append(rest, x)
		}
	}
	a.pending = rest
}
