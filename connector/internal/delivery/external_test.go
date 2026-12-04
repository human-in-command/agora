package delivery

// The "externe" mark in the header of the dropped text, when Agora serves it
// (`message.external`); nothing otherwise.

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

func externalItem(t *testing.T, external string) *pyjson.Object {
	t.Helper()
	ext := ""
	if external != "" {
		ext = `, "external": ` + external
	}
	v, err := pyjson.Load([]byte(`{"kind": "message", "cursor": "9.0", "message": {"id": 9,
		"thread": {"id": 4, "subject": "Recette"}, "author": {"handle": "essai@pc"},
		"content": "bonjour", "created_at": "2026-10-07T20:00:00Z"` + ext + `}}`))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func header(t *testing.T, item *pyjson.Object) string {
	t.Helper()
	m, err := Normalize(item)
	if err != nil {
		t.Fatal(err)
	}
	return strings.SplitN(Format(m, false, false, "commande"), "\n", 2)[0]
}

func TestExternalWithTeam(t *testing.T) {
	got := header(t, externalItem(t, `{"name": "Essai", "team": "Recette"}`))
	want := "[Agora thread 4 · msg 9] essai@pc · external (Essai, Recette)"
	if got != want {
		t.Errorf("\n got : %q\nwant : %q", got, want)
	}
}

func TestExternalWithoutTeam(t *testing.T) {
	got := header(t, externalItem(t, `{"name": "Essai", "team": null}`))
	if !strings.HasSuffix(got, " · external (Essai)") {
		t.Errorf("got %q", got)
	}
}

func TestWithoutMentionNothingChanges(t *testing.T) {
	for _, ext := range []string{"", "null"} {
		got := header(t, externalItem(t, ext))
		if got != "[Agora thread 4 · msg 9] essai@pc" {
			t.Errorf("external=%q : got %q", ext, got)
		}
	}
}
