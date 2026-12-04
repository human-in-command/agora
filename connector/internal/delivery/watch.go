package delivery

// The idle watch of a ZCode session, service side: `agora attendre` holds a
// connection open on the service socket; as long as it holds it, the service
// says the session is "listening" in its stream (the watch no longer beats
// to Agora with the token, which removes an audit finding). The watch reads
// the mailbox itself (same atomic rename unread/ → read/ as ZCode: a single
// way delivers a message); the service only serves to know it is up.

import (
	"fmt"
	"io"
	"net"
	"sync"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// Watches: the watches that are up, by session (tool, key).
type Watches struct {
	mu sync.Mutex
	n  map[string]int
}

func watchKey(tool, key string) string { return tool + "|" + key }

// Up: does a watch hold its connection for this session?
func (v *Watches) Up(tool, key string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.n[watchKey(tool, key)] > 0
}

func (v *Watches) change(k string, d int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.n == nil {
		v.n = map[string]int{}
	}
	v.n[k] += d
	if v.n[k] <= 0 {
		delete(v.n, k)
	}
}

// Wait: the long `wait` request of the local socket. Refusal (a
// response): unreadable session, not delivered here, or a watch that is not
// the session's (the served ZCode process is not in its ancestry).
// Otherwise, no response: the connection is held until the watch leaves.
func (v *Watches) Wait(l *Deliverer, protocol int) local.LongCommand {
	return func(req map[string]any, pid int, aPID bool, c net.Conn) *pyjson.Object {
		rep := func(code int, output string) *pyjson.Object {
			return pyjson.O("v", protocol, "code", code, "output", output, "notes", []any{})
		}
		sig := asMap(req["signal"])
		key, _ := sig["key"].(string)
		if !reKey.MatchString(key) {
			return rep(2, "usage: watch without a session (--session sess_…)")
		}
		// "zcode" by default (compatibility, an older watch does not send it
		// yet); another tool could one day hold its own idle watch the same
		// way.
		tool, _ := sig["tool"].(string)
		if tool == "" {
			tool = "zcode"
		}
		s := l.ServedByKey(tool, key)
		if s == nil {
			return rep(1, "refusal not_served: the session "+key+" is not delivered by the connector of this machine")
		}
		if p, ok := pidOf(s.Signal); ok {
			pair := pid
			if !aPID {
				pair = 0
			}
			if err := local.VerifyAncestry(tool, p, true, pair, l.Machine); err != nil {
				return rep(1, "refusal "+err.Error())
			}
		}
		k := watchKey(tool, key)
		v.change(k, 1)
		l.journal(fmt.Sprintf("watch for session %d listening", s.SessionID))
		defer func() {
			v.change(k, -1)
			l.journal(fmt.Sprintf("veille de la session %d partie", s.SessionID))
		}()
		_, _ = io.Copy(io.Discard, c) // until the watch leaves (or the service stops)
		return nil
	}
}
