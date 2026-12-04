package installation

import (
	"strings"
	"testing"
)

// The response of POST /v2/enroll/installation/verifier, read into what the
// page and the text say before validation.
func TestReadVerification(t *testing.T) {
	cases := []struct {
		status       int
		rep          map[string]any
		currentState string
		pattern      string
	}{
		{200, map[string]any{"machine": "nomade", "etat": "libre"}, NameFree, "available"},
		{200, map[string]any{"machine": "p52", "etat": "existe"}, NameExists, "p52 is already enrolled"},
		{200, map[string]any{"machine": "p52", "etat": "liee", "liee": "p52"}, NameBound, "reinstalls p52"},
		{400, map[string]any{"error": "code_expire", "why": "Ce code d'installation a expiré (10 min)."}, NameUnverifiable, "expiré"},
		{400, map[string]any{"error": "code_mal_forme", "why": "Code mal formé : caractère « ~ »."}, NameUnverifiable, "« ~ »"},
		{404, map[string]any{"error": "not_found"}, NameUnverifiable, "cannot be checked"},
		{200, map[string]any{"etat": "bizarre"}, NameUnverifiable, "cannot be checked"},
	}
	for _, c := range cases {
		v := readVerification("nomade", c.status, served(c.rep))
		if v.State != c.currentState || !strings.Contains(v.Message, c.pattern) {
			t.Errorf("%d %v → %+v ; attendu %s et %q", c.status, c.rep, v, c.currentState, c.pattern)
		}
	}
}

func TestListWithExistingMachine(t *testing.T) {
	d := &Detection{MachineName: "p52", Verification: &NameCheck{Machine: "p52", State: NameExists,
		Message: "p52 est déjà enrôlée sur Agora, avec un jeton actif"}}
	dc := DefaultDecisions(d)
	l := List(d, dc)
	if !strings.Contains(l, "\"replace\"") || !strings.Contains(l, "Replace machine p52 (its token will be revoked") {
		t.Fatalf("le choix de remplacer est offert :\n%s", l)
	}
	dc2, done, err := Prompt(d, dc, "remplacer")
	if err != nil || done || !dc2.Replace {
		t.Fatalf("remplacer : %+v %v %v", dc2, done, err)
	}
	if !strings.Contains(List(d, dc2), "[x] Replace machine p52") {
		t.Fatal("le remplacement choisi se voit")
	}
	dc3, _, _ := Prompt(d, dc2, "nom nomade")
	if dc3.Replace {
		t.Fatal("un autre nom annule le remplacement")
	}
	// Machine already enrolled: no replacement.
	d.Enrolled = true
	if _, _, err := Prompt(d, dc, "remplacer"); err == nil {
		t.Fatal("refusé sur une machine enrôlée")
	}
}

func TestListNameRule(t *testing.T) {
	d := &Detection{MachineName: "nomade"}
	if !strings.Contains(List(d, DefaultDecisions(d)), NameRule) {
		t.Fatal("la règle du nom est dite à côté du nom")
	}
}

func TestLegacyListMultilineDetail(t *testing.T) {
	d := &Detection{MachineName: "nomade", Items: []Item{{ID: "ancien:0", Kind: KindLegacy,
		Label: "Supprimer ~/.local/share/agora", Detail: "agora-hook\nagora-relay.py"}}}
	l := List(d, DefaultDecisions(d))
	if !strings.Contains(l, "Legacy Agora installation") || !strings.Contains(l, "[ ] Supprimer") ||
		!strings.Contains(l, "\n         agora-relay.py") {
		t.Fatalf("liste :\n%s", l)
	}
}
