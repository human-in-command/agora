package operations

// Handing off — `agora relais <session>` asks for it, `agora passation`
// (text on standard input) deposits the handoff note. The output repeats the
// server's sentence (`ligne`), which says the Paris time.

import (
	"agora/connector/internal/v3fake"
	"testing"

	"agora/connector/internal/pyjson"
)

func response(t *testing.T, s string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func TestHandoffLine(t *testing.T) {
	r := response(t, `{"relais": {"id": 5, "etat": "passation"}, "ligne": "a#devops écrit sa passation (avant 14:15)"}`)
	got := HandoffLine(note(r))
	want := "ok handoff #5 · a#devops écrit sa passation (avant 14:15)"
	if got != want {
		t.Fatalf("%q, attendu %q", got, want)
	}
}

func TestHandoffNoteLineLaunched(t *testing.T) {
	r := response(t, `{"relais": {"id": 5, "etat": "lancement"}, "ligne": "relève lancée (action 71)"}`)
	got := HandoffNoteLine(note(r))
	want := "ok handoff note deposited (relay #5) · relève lancée (action 71)"
	if got != want {
		t.Fatalf("%q, attendu %q", got, want)
	}
}

func TestHandoffNoteLineAbandoned(t *testing.T) {
	r := response(t, `{"relais": {"id": 5, "etat": "abandonne", "raison": "aucun poste vivant"}, "ligne": "x"}`)
	got := HandoffNoteLine(note(r))
	want := "handoff note kept, but relay #5 abandoned: aucun poste vivant — you stay in place, go on with your work"
	if got != want {
		t.Fatalf("%q, attendu %q", got, want)
	}
}

// note: a handoff response as the server sends it.
func note(r *pyjson.Object) *pyjson.Object {
	return pyjson.Obj(v3fake.Fixture("POST /api/v3/sessions/61/handoff-note", r))
}
