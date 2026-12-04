package operations

// Taking an announcement opens the 1-1 thread between the volunteer and the
// announcer; the output of `agora prendre` names it.

import (
	"testing"

	"agora/connector/internal/pyjson"
)

func takenResponse(t *testing.T, thread string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(`{"request_id": 9, "thread_id": 4, "liaison_thread_id": ` + thread +
		`, "announcement": {"team": {"id": 7, "name": "Recette"}, "line": "prise par toi"}}`))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func TestTakeNamesOneToOneThread(t *testing.T) {
	got := TakenLine("9", takenResponse(t, "12"))
	want := "ok announcement #9 · team announcement Recette — prise par toi · thread 4 · 1-1 thread #12"
	if got != want {
		t.Fatalf("%q, attendu %q", got, want)
	}
}

func TestTakeWithoutOneToOneThread(t *testing.T) {
	got := TakenLine("9", takenResponse(t, "null"))
	want := "ok announcement #9 · team announcement Recette — prise par toi · thread 4"
	if got != want {
		t.Fatalf("%q, attendu %q", got, want)
	}
}
