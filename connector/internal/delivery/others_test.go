package delivery

// Agora no longer serves the machine of another owner's agent — its author
// arrives without `handle`, with its name. The dropped text names it (never
// "Agora", which designates a message without an author); a trail entry of
// another's carries the "externe" mark.

import (
	"testing"

	"agora/connector/internal/pyjson"
)

func load(t *testing.T, raw string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return wireItem(pyjson.Obj(v))
}

func TestOthersAuthorByName(t *testing.T) {
	got := header(t, load(t, `{"kind": "message", "cursor": "9.0", "message": {"id": 9,
		"thread": {"id": 4, "subject": "Recette"},
		"author": {"handle": null, "name": "essai-claude", "machine": null, "externe": true},
		"content": "bonjour", "created_at": "2026-10-07T20:00:00Z",
		"external": {"name": "essai-claude", "team": "Data"}}}`))
	want := "[Agora thread 4 · msg 9] essai-claude · external (essai-claude, Data)"
	if got != want {
		t.Errorf("\n got : %q\nwant : %q", got, want)
	}
}

func TestOthersBreadcrumbExternal(t *testing.T) {
	got := header(t, load(t, `{"kind": "ariane", "cursor": "0.3", "ariane": {"id": 3,
		"thread": {"id": 4, "subject": "Recette"}, "kind": "signe", "line": "regarde",
		"from": {"handle": null, "name": "essai-claude"}, "created_at": "x",
		"external": {"name": "Camille", "team": "Data"}}}`))
	want := "[Agora · Ariane thread] life sign — essai-claude · external (Camille, Data) — thread 4 \"Recette\""
	if got != want {
		t.Errorf("\n got : %q\nwant : %q", got, want)
	}
}

func TestOwnBreadcrumbUnchanged(t *testing.T) {
	got := header(t, load(t, `{"kind": "ariane", "cursor": "0.3", "ariane": {"id": 3,
		"thread": {"id": 4, "subject": "Recette"}, "kind": "signe", "line": "regarde",
		"from": {"handle": "liaison@sentinel", "name": "liaison"}, "created_at": "x"}}`))
	want := "[Agora · Ariane thread] life sign — liaison@sentinel — thread 4 \"Recette\""
	if got != want {
		t.Errorf("\n got : %q\nwant : %q", got, want)
	}
}
