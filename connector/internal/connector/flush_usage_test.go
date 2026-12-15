package connector

import (
	"testing"

	"agora/connector/internal/pyjson"
)

// TestFlushTarget: the session a terminate action names, read from its
// parameters (key required, server id carried when present).
func TestFlushTarget(t *testing.T) {
	cases := []struct {
		name    string
		params  *pyjson.Object
		wantKey string
		wantSID any
		wantOK  bool
	}{
		{"spawn terminate: key and id", pyjson.O("session_key", "k1", "session_id", 7, "job", "j"), "k1", int64(7), true},
		{"spawn terminate: key only", pyjson.O("session_key", "k2", "job", "j"), "k2", nil, true},
		{"outside launch: key, id and pid", pyjson.O("session_key", "k3", "session_id", 9, "pid", 4242, "via", "pid"), "k3", int64(9), true},
		{"terminate by job only: nothing to flush", pyjson.O("job", "j"), "", nil, false},
		{"empty key: nothing to flush", pyjson.O("session_key", "", "session_id", 3), "", nil, false},
		{"malformed id: key alone", pyjson.O("session_key", "k4", "session_id", "sept"), "k4", nil, true},
	}
	for _, c := range cases {
		key, sid, ok := flushTarget(c.params)
		if ok != c.wantOK || key != c.wantKey || sid != c.wantSID {
			t.Errorf("%s: (%q, %v, %v), attendu (%q, %v, %v)", c.name, key, sid, ok, c.wantKey, c.wantSID, c.wantOK)
		}
	}
}

// TestSessionIDOfKey: the server id of a session key among the served ones.
func TestSessionIDOfKey(t *testing.T) {
	list := []*pyjson.Object{
		pyjson.O("session_id", 5, "session_key", "a"),
		pyjson.O("session_id", 7, "session_key", "b"),
		pyjson.O("session_key", "c"), // no id: not usable
	}
	cases := []struct {
		name     string
		sessions []*pyjson.Object
		key      string
		want     int64
		wantOK   bool
	}{
		{"first match", list, "a", 5, true},
		{"second match", list, "b", 7, true},
		{"key without id", list, "c", 0, false},
		{"unknown key", list, "zz", 0, false},
		{"empty key", list, "", 0, false},
		{"no sessions", nil, "a", 0, false},
	}
	for _, c := range cases {
		got, ok := sessionIDOfKey(c.sessions, c.key)
		if ok != c.wantOK || got != c.want {
			t.Errorf("%s: (%d, %v), attendu (%d, %v)", c.name, got, ok, c.want, c.wantOK)
		}
	}
}

// TestServedSessions: the filter of the GET /api/v3/connector/sessions
// answer (same as ReadSessions).
func TestServedSessions(t *testing.T) {
	r := pyjson.O("sessions", []any{pyjson.O("session_id", 1), pyjson.O("session_key", "x"), 3, "noise"})
	got := servedSessions(r)
	if len(got) != 1 {
		t.Fatalf("%d sessions kept, attendu 1", len(got))
	}
	if n, ok := pyjson.Int(got[0].Get("session_id")); !ok || n != 1 {
		t.Errorf("kept session: (%d, %v)", n, ok)
	}
}
