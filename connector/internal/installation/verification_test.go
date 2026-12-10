package installation

import (
	"io"
	"net/http"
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
		{200, map[string]any{"machine": "p52", "etat": "existe"}, NameExists, "p52 already exists"},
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

// A name taken: the list says the two ways out, and no other.
func TestListWithExistingMachine(t *testing.T) {
	d := &Detection{MachineName: "p52", Verification: &NameCheck{Machine: "p52", State: NameExists, Message: NameTaken("p52")}}
	l := List(d, DefaultDecisions(d))
	if !strings.Contains(l, "\"Reconnect\"") || !strings.Contains(l, "name <other>") {
		t.Fatalf("the two ways out:\n%s", l)
	}
	if _, _, err := Prompt(d, DefaultDecisions(d), "replace"); err == nil {
		t.Fatal("replacing is no longer a choice")
	}
}

// Confirming a name taken changes nothing and leaves the page open.
func TestPageNameTaken(t *testing.T) {
	state := NameExists
	d := &Detection{MachineName: "p52", verify: func(name string) *NameCheck { return &NameCheck{Machine: name, State: state} }}
	applied := make(chan string, 1)
	p := &Page{Detection: d, Progress: &Progress{}, Apply: func(dc Decisions, _ *Progress) { applied <- dc.MachineName }}
	confirm := func(name string) *response {
		r := &response{h: http.Header{}, status: http.StatusOK}
		p.validate(r, &http.Request{Method: http.MethodPost, Body: io.NopCloser(strings.NewReader(`{"machine":"` + name + `"}`))})
		return r
	}
	if r := confirm("p52"); r.status != http.StatusConflict || !strings.Contains(r.body.String(), "Reconnect") {
		t.Fatalf("name taken: %d %s", r.status, r.body.String())
	}
	state = NameFree
	if r := confirm("other"); r.status != http.StatusAccepted || <-applied != "other" {
		t.Fatalf("another name: %d %s", r.status, r.body.String())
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
