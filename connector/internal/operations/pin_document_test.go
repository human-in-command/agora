package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func pinnedDoc(title string, pinned string) *pyjson.Object {
	var le any
	if pinned != "" {
		le = pinned
	}
	return pyjson.O("id", int64(954), "title", title, "epingle_le", le)
}

func TestPinAndUnpinDocument(t *testing.T) {
	g, seenSet := responses(pinnedDoc("Cadre", ""), pinnedDoc("Cadre", "2026-11-26T18:50:00Z"))
	output, err := g.pinDoc(A{"thread": int64(2479), "kind": "document", "n": int64(954)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "\"Cadre\" pinned (📌 given to read at handoffs)" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 2 || (*seenSet)[0].path != "/v2/threads/2479/documents/954" || (*seenSet)[1].path != "/v2/threads/2479/documents/954/epingler" {
		t.Fatalf("appels : %+v", *seenSet)
	}

	le := "2026-11-26T18:50:00Z"
	g2, _ := responses(pinnedDoc("Cadre", le), pinnedDoc("Cadre", le))
	if s2, err := g2.pinDoc(A{"thread": int64(2479), "kind": "document", "n": int64(954)}, nil); err != nil || s2.Text != "already pinned" {
		t.Fatalf("déjà épinglé : %+v / %v", s2, err)
	}

	g3, seen3 := responses(pinnedDoc("Plan", le), pinnedDoc("Plan", ""))
	if s3, err := g3.unpinDoc(A{"thread": int64(2479), "kind": "deck", "n": int64(7)}, nil); err != nil || s3.Text != "\"Plan\" unpinned" {
		t.Fatalf("désépingler : %+v / %v", s3, err)
	}
	if (*seen3)[1].path != "/v2/threads/2479/travail/7/desepingler" {
		t.Fatalf("chemin travail : %+v", (*seen3)[1])
	}
}

func TestDocumentsPinnedFirstAndDepositPin(t *testing.T) {
	items := pyjson.O("items", []any{
		pyjson.O("id", int64(960), "title", "Note récente", "author", pyjson.O("handle", "a@sentinel"), "created_at", "2026-11-26T19:00:00Z"),
		pyjson.O("id", int64(954), "title", "Cadre", "author", pyjson.O("handle", "b@sentinel"), "created_at", "2026-11-26T18:00:00Z", "epingle_le", "2026-11-26T18:50:00Z"),
	})
	g, _ := responses(items)
	output, err := g.documents(A{"thread": int64(2479)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(output.Text, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "#954 \"Cadre\" · 📌 pinned") {
		t.Fatalf("ordre et marque épinglé : %q", output.Text)
	}

	txt := "# Contenu"
	gDep, seenRepos := responses(pyjson.O("id", int64(955), "title", "Référentiel", "epingle_le", "2026-11-26T19:05:00Z"))
	sDep, err := gDep.deposit(A{"thread": int64(2479), "title": "Référentiel", "pin": true}, &txt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sDep.Text, "📌 pinned") {
		t.Errorf("sortie deposer --epingler : %q", sDep.Text)
	}
	body := pyjson.Obj((*seenRepos)[0].body)
	if !pyjson.Truthy(body.Get("epingle")) {
		t.Errorf("corps sans epingle=true : %+v", body)
	}
}

func TestGrammarPinDocument(t *testing.T) {
	gr, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	r, err := gr.Parse([]string{"epingler-document", "2479", "document", "954"})
	if err != nil || r.Command != "pin-document" || r.Args["kind"] != "document" {
		t.Fatalf("analyse : %+v / %v", r, err)
	}
	r2, err := gr.Parse([]string{"desepingler-document", "2479", "travail", "7"})
	if err != nil || r2.Args["kind"] != "deck" {
		t.Fatalf("alias travail -> assemblage : %+v / %v", r2, err)
	}
}
