// The state on the machine: the persistence of the served sessions (for
// resumption after a restart of the connector).
package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// -- the state on the machine ----------------------------------------------

// stateLine: a validated signal, as a state line (Signal.View already carries
// the same omission of untransmitted fields; only the token has an extra
// rule, kept only if `garder`).
func stateLine(sig contract.Signal, keep bool) *pyjson.Object {
	v := sig.View()
	if !keep {
		delete(v, "token")
	}
	o := pyjson.New()
	for _, k := range SignalFields {
		if x, ok := v[k]; ok {
			o.Set(k, x)
		}
	}
	return o
}

// resumeLater keeps a session whose tool the owner has just excluded among
// those to resume: it is served again once the tool is allowed again.
func (l *Deliverer) resumeLater(s *Served) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s.closed {
		return
	}
	sig := s.Signal
	sig.SessionID, sig.WithSessionID = s.SessionID, true
	if sl, ok := s.Delivery.(contract.SignalledAt); ok {
		sig.SignalledAt, sig.WithSignalledAt = sl.SignalledAt(), true
	}
	// Through JSON, like a line read back from the state file.
	d := json.NewDecoder(strings.NewReader(pyjson.DumpsAscii(stateLine(sig, true))))
	d.UseNumber()
	var line map[string]any
	if d.Decode(&line) != nil {
		return
	}
	var rest []map[string]any
	for _, x := range l.toResume {
		if n, _ := pyjson.Int(x["session_id"]); n != s.SessionID {
			rest = append(rest, x)
		}
	}
	l.toResume = append(rest, line)
}

// Persist follows `persister`: the state (0600, atomic).
func (l *Deliverer) Persist() {
	if l.File == "" {
		return
	}
	l.mu.Lock()
	lines := []any{}
	servedList := map[int64]bool{}
	for _, s := range l.list() {
		if s.closed {
			continue
		}
		sig := s.Signal
		sig.SessionID, sig.WithSessionID = s.SessionID, true
		if sl, ok := s.Delivery.(contract.SignalledAt); ok {
			sig.SignalledAt, sig.WithSignalledAt = sl.SignalledAt(), true
		}
		lines = append(lines, stateLine(sig, l.KeepTokens))
		servedList[s.SessionID] = true
	}
	for _, raw := range l.toResume {
		if n, _ := pyjson.Int(raw["session_id"]); !servedList[n] {
			if sig, err := ReadSignal(raw); err == nil {
				lines = append(lines, stateLine(sig, l.KeepTokens))
			}
		}
	}
	l.mu.Unlock()
	body := pyjson.DumpsAscii(pyjson.O("version", 1, "sessions", lines))
	if err := machine.WriteAtomic(l.File, []byte(body), 0o600); err != nil {
		l.journal(fmt.Sprintf("delivery state not written (%T)", err))
	}
}

// Resume follows `reprendre`: at startup, the sessions the connector was
// serving (their cursors are at Agora's).
func (l *Deliverer) Resume() []int64 {
	if l.File == "" {
		return nil
	}
	b, err := os.ReadFile(l.File)
	if err != nil {
		return nil
	}
	var raw map[string]any
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if d.Decode(&raw) != nil {
		return nil
	}
	l.mu.Lock()
	if list, ok := raw["sessions"].([]any); ok {
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				l.toResume = append(l.toResume, contract.Renamed(m, contract.LegacySignalKeys))
			}
		}
	}
	l.mu.Unlock()
	return l.ResumePending()
}

// ResumePending follows `reprendre_en_attente`.
func (l *Deliverer) ResumePending() []int64 {
	l.mu.Lock()
	todo := append([]map[string]any(nil), l.toResume...)
	l.mu.Unlock()
	var resumedList []int64
	for _, raw := range todo {
		if l.toolState(pyjson.Str(raw["tool"])) == "exclu" {
			continue // the owner may allow the tool again
		}
		sig, err := ReadSignal(raw)
		if err == nil {
			_, err = l.serve(sig, 0, false, true)
		}
		if err == nil {
			resumedList = append(resumedList, sig.SessionID)
		} else {
			var rl *DeliveryRefusal
			code, why := "erreur_connecteur", fmt.Sprintf("%T", err)
			if errors.As(err, &rl) {
				code, why = rl.Code, rl.Why
			}
			if code == "agora_injoignable" || strings.HasPrefix(code, "http_5") {
				continue // Agora comes back: at the next try
			}
			// a dead but wakeable Claude session (the connector knows its
			// conversation: it will restart it) is not abandoned — its line
			// remains, resumed at the next try.
			if code == "session_introuvable" {
				if o := l.Tools[pyjson.Str(raw["tool"])]; o != nil {
					if rc, ok := o.(contract.ConnectorWakeup); ok && rc.WokenByConnector(pyjson.Str(raw["key"])) {
						continue
					}
				}
			}
			l.journal(fmt.Sprintf("session %s not resumed: %s (%s)", pyjson.Str(raw["session_id"]), code, why))
		}
		l.mu.Lock()
		var rest []map[string]any
		for _, x := range l.toResume {
			if !reflect.DeepEqual(x, raw) {
				rest = append(rest, x)
			}
		}
		l.toResume = rest
		l.mu.Unlock()
	}
	l.mu.Lock()
	l.resumedAt = l.Clock()
	l.mu.Unlock()
	l.Persist()
	return resumedList
}
