package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// agora deposer --remplace <d> — a new version of the document, which keeps
// its number. The body goes to POST …/documents/<d>/version; the output says
// the number, the version and who will see it as modified; nothing sent if
// the command contradicts itself.

func version(n int64, audience, human string, unchanged bool) *pyjson.Object {
	r := pyjson.O("id", int64(396), "title", "Plan", "version", n,
		"destinataire", audience, "inchange", unchanged)
	if human != "" {
		r.Set("destinataire_humain", human)
	}
	return r
}

func TestReplaceSendsVersion(t *testing.T) {
	text := "le texte à jour"
	g, seenSet := responses(version(3, "humain", "Clara", false))
	output, err := g.deposit(A{"thread": int64(98), "replaces": int64(396)}, &text)
	if err != nil {
		t.Fatal(err)
	}
	if v := (*seenSet)[0]; v.method != "POST" || v.path != "/v2/threads/98/documents/396/version" {
		t.Errorf("appel : %+v", v)
	}
	c := sentBody(t, seenSet)
	if c.Get("content") != "le texte à jour" || c.Get("title") != nil {
		t.Errorf("corps : %+v", c)
	}
	if output.Text != "ok document #396 v3 · thread 98 (Clara will see it modified)" {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestReplaceChangesTitle(t *testing.T) {
	text := "x"
	g, seenSet := responses(version(2, "humain", "Clara", false))
	if _, err := g.deposit(A{"thread": int64(98), "replaces": int64(396), "title": "Plan v2"}, &text); err != nil {
		t.Fatal(err)
	}
	if c := sentBody(t, seenSet); c.Get("title") != "Plan v2" {
		t.Errorf("corps : %+v", c)
	}
}

func TestReplaceNoteAndUnchanged(t *testing.T) {
	text := "x"
	g, _ := responses(version(2, "agents", "", false))
	output, err := g.deposit(A{"thread": int64(98), "replaces": int64(396)}, &text)
	if err != nil || output.Text != "ok document #396 v2 · thread 98 (agent note)" {
		t.Errorf("note : %q / %v", output.Text, err)
	}
	g, _ = responses(version(1, "humain", "Clara", true))
	output, err = g.deposit(A{"thread": int64(98), "replaces": int64(396)}, &text)
	if err != nil || !strings.Contains(output.Text, "v1 · thread 98 · unchanged") || strings.Contains(output.Text, "modified") {
		t.Errorf("inchangé : %q / %v", output.Text, err)
	}
}

func TestReplaceRefusesContradictions(t *testing.T) {
	text := "x"
	for _, a := range []A{
		{"thread": int64(98), "replaces": int64(396), "note": true},
		{"thread": int64(98), "replaces": int64(396), "for_human": true},
		{"thread": int64(98), "replaces": int64(396), "display": "large"},
	} {
		g, seenSet := responses()
		if _, err := g.deposit(a, &text); err == nil {
			t.Errorf("%v accepté", a)
		}
		if len(*seenSet) != 0 {
			t.Errorf("%v : appel parti", a)
		}
	}
}

func TestDepositWithoutTitleNorReplaceRefused(t *testing.T) {
	text := "x"
	g, seenSet := responses()
	if _, err := g.deposit(A{"thread": int64(98)}, &text); err == nil {
		t.Error("dépôt sans titre accepté")
	}
	if len(*seenSet) != 0 {
		t.Error("appel parti sans titre")
	}
}

func TestVersionShownInLists(t *testing.T) {
	doc := func(id, v int64) *pyjson.Object {
		return pyjson.O("id", id, "title", "Plan", "version", v, "created_at", "2026-10-30T10:00:00Z",
			"author", pyjson.O("name", "nexus", "machine", "sentinel"), "destinataire", "humain",
			"destinataire_humain", "Clara")
	}
	g, _ := responses(pyjson.O("items", []any{doc(1, 1), doc(2, 3)}))
	output, err := g.documents(A{"thread": int64(98)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := strings.Split(output.Text, "\n")
	if len(l) != 2 || strings.Contains(l[0], " v1") || !strings.Contains(l[1], " · v3") {
		t.Errorf("liste : %q", output.Text)
	}
	g, _ = responses(pyjson.O("id", int64(2), "title", "Plan", "version", int64(3), "content", "texte",
		"created_at", "2026-10-30T10:00:00Z", "author", pyjson.O("name", "nexus", "machine", "sentinel")))
	output, err = g.document(A{"thread": int64(98), "d": int64(2)}, nil)
	if err != nil || !strings.Contains(output.Text, "(document #2 · v3 · ") {
		t.Errorf("document : %q / %v", output.Text, err)
	}
}

func TestGrammarKnowsReplace(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.Parse([]string{"deposer", "98", "--remplace", "396"})
	if err != nil || r.Args["replaces"] != int64(396) || r.Args["title"] != nil {
		t.Fatalf("deposer --remplace : %+v / %v", r, err)
	}
	r, err = g.Parse([]string{"deposer", "98", "--titre", "Brief"})
	if err != nil || r.Args["replaces"] != nil {
		t.Fatalf("deposer --titre : %+v / %v", r, err)
	}
	if _, err := g.Parse([]string{"deposer", "98", "--remplace", "abc"}); err == nil {
		t.Error("--remplace non numérique accepté")
	}
}
