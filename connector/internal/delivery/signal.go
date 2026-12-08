// The signal of a hook shim (`Signal`): reading it from raw JSON.
package delivery

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// -- the signals -----------------------------------------------------------

func sigText(v any) (string, bool) { s, ok := v.(string); return s, ok }

// ReadSignal follows `lire_signal`: the signal of a hook shim (or taken back
// from the state, or already built by `accueil.Deliver`), validated.
// Validation works on the received JSON object (map or *pyjson.Object) and
// only builds the contrat.Signal at the end, once each field is known good;
// an already built contrat.Signal (Deliver, the ZCode hook shims) is first
// turned back into a map by Signal.View (same fields, validated again).
func ReadSignal(raw any) (contract.Signal, error) {
	var zero contract.Signal
	m := contract.Renamed(asMap(raw), contract.LegacySignalKeys)
	if m == nil {
		return zero, refusal("signal_illisible", "JSON object expected")
	}
	fields := map[string]any{}
	for _, k := range SignalFields {
		if v, ok := m[k]; ok {
			fields[k] = v
		}
	}
	tool, ok := sigText(fields["tool"])
	if !ok || tool == "" {
		return zero, refusal("signal_illisible", "missing tool")
	}
	sid, ok := pyjson.Int(fields["session_id"])
	if !ok || sid <= 0 {
		return zero, refusal("signal_illisible", "missing session_id (Agora number)")
	}
	key, ok := sigText(fields["key"])
	if !ok || !reKey.MatchString(key) {
		return zero, refusal("signal_illisible", "missing or unreadable tool session key")
	}
	s := contract.Signal{Tool: tool, SessionID: sid, WithSessionID: true, Key: key}
	if v, present := fields["pid"]; present && v != nil {
		p, ok := pyjson.IntValue(v)
		if !ok || p <= 1 {
			return zero, refusal("signal_illisible", "unreadable pid")
		}
		s.PID, s.WithPID = p, true
	}
	texts := map[string]*string{"socket": &s.Socket, "token": &s.Token, "mode": &s.Mode,
		"name": &s.Name, "repository": &s.Repository, "cwd": &s.Cwd, "access": &s.Access}
	for _, k := range []string{"socket", "token", "mode", "name", "repository", "cwd", "access"} {
		if v, present := fields[k]; present && v != nil {
			sv, ok := v.(string)
			if !ok {
				return zero, refusal("signal_illisible", k+": string expected")
			}
			*texts[k] = sv
		}
	}
	s.Access = contract.AccessFromWire(s.Access)
	if s.Access != "" && s.Access != "api" && s.Access != "commande" {
		s.Access = "api"
	}
	if v, present := fields["mailbox"]; present && v != nil {
		if b, ok := v.(bool); ok {
			s.Inbox, s.WithInbox = b, true
		}
	}
	if v, present := fields["signalled_at"]; present && v != nil {
		if f, ok := pyjson.Number(v); ok {
			s.SignalledAt, s.WithSignalledAt = f, true
		}
	}
	s.Action = actionOf(fields["action"])
	return s, nil
}

// asMap: a JSON object (map, *pyjson.Object or already built contrat.Signal)
// as a map; nil otherwise.
func asMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case contract.Signal:
		return x.View()
	case *pyjson.Object:
		if x == nil {
			return nil
		}
		m := map[string]any{}
		for _, k := range x.Keys() {
			m[k] = x.Get(k)
		}
		return m
	}
	return nil
}

// actionOf: the spawn action number of a signal; 0 if it is absent or
// unreadable — never a refusal: Agora then attaches by key, as before.
func actionOf(v any) int64 {
	if _, b := v.(bool); b {
		return 0
	}
	if n, ok := pyjson.Int(v); ok && n > 0 {
		return n
	}
	return 0
}

func pidOf(s contract.Signal) (int, bool) { return s.PID, s.WithPID && s.PID > 0 }
