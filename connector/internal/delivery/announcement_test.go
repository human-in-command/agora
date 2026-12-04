package delivery

// An announcement dropped into a listening liaison says the team and the
// state ("à prendre", "prise par …"); to be taken, the footer says how to
// volunteer, and to stay silent otherwise.

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

func announcementItem(t *testing.T, currentState, line string) Message {
	t.Helper()
	v, err := pyjson.Load([]byte(`{"kind": "message", "cursor": "9.0", "message": {"id": 9,
		"kind": "demande", "thread": {"id": 4, "subject": "Recette"},
		"author": {"handle": "sentinel-control-claude@sentinel"}, "content": "Qui connaît le schéma ?",
		"created_at": "2026-10-07T20:00:00Z", "request": {"recipients": [], "for_me": false,
		"announcement": {"team": {"id": 7, "name": "Recette"}, "state": "` + currentState + `",
		"line": "` + line + `"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Normalize(pyjson.Obj(v))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAnnouncementToTake(t *testing.T) {
	text := Format(announcementItem(t, "open", "à prendre"), false, true, "commande")
	lines := strings.Split(text, "\n")
	want := "[Agora thread 4 · msg 9] sentinel-control-claude@sentinel · announcement to the whole team Recette — à prendre"
	if lines[0] != want {
		t.Fatalf("en-tête %q, attendu %q", lines[0], want)
	}
	footer := lines[len(lines)-1]
	if !strings.Contains(footer, "agora take 9") || !strings.Contains(footer, "do not answer in the thread") {
		t.Fatalf("pied %q", footer)
	}
	if strings.Contains(text, "agora write") {
		t.Fatalf("une annonce à prendre n'invite pas à écrire dans le fil : %q", text)
	}
	if api := Format(announcementItem(t, "open", "à prendre"), false, true, "api"); !strings.Contains(api, "POST /api/v3/requests/9/take") {
		t.Fatalf("api : %q", api)
	}
}

func TestAnnouncementTaken(t *testing.T) {
	text := Format(announcementItem(t, "taken", "prise par essai"), false, true, "commande")
	if !strings.HasPrefix(text, "[Agora thread 4 · msg 9] sentinel-control-claude@sentinel · announcement to the whole team Recette — prise par essai\n") {
		t.Fatalf("texte %q", text)
	}
	if strings.Contains(text, "agora prendre") {
		t.Fatalf("une annonce prise ne se propose plus : %q", text)
	}
}
