package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// `agora travail <ouvrir|liste|lire>` and `agora bloc
// <ajouter|modifier|deplacer|archiver|lire>` — one call per operation, on
// the block's route (the thread and its number: never a new deposit of the
// document); --version mandatory for any write of an existing block, checked
// before sending; the server decides the rest (outdated version, owner).

func txt(s string) *string { return &s }

func block(id, version int64) *pyjson.Object {
	return pyjson.O("id", id, "document_id", int64(7), "thread_id", int64(88), "position", int64(2),
		"type", "texte", "contenu", "## Besoin\nUn texte.", "piece", nil, "legende", nil,
		"version", version, "proprietaire", pyjson.O("handle", "nexus@sentinel"),
		"modifie_par", pyjson.O("handle", "nexus@sentinel"), "modifie_le", "2026-10-09T18:05:00Z",
		"archive", false)
}

func TestDeckOpen(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(7), "title", "Plan de recette"), nil)
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Plan de recette"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok deck #7 \"Plan de recette\" · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 1 || (*seenSet)[0].method != "POST" || (*seenSet)[0].path != "/v2/threads/88/travail" ||
		jsonBody((*seenSet)[0].body) != `{"title": "Plan de recette"}` {
		t.Fatalf("appels : %+v", *seenSet)
	}
}

// --nature leaves in the body; absent, it is not there (the server sets
// `trancher`).
func TestDeckOpenReadKind(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(8), "title", "Maquettes", "nature", "lire"), nil)
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Maquettes", "kind": "read"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok deck to read #8 \"Maquettes\" · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 1 || jsonBody((*seenSet)[0].body) != `{"title": "Maquettes", "nature": "lire"}` {
		t.Fatalf("appels : %+v", *seenSet)
	}
}

func TestDeckOpenMissingKind(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(7), "title", "Plan", "nature", "trancher"), nil)
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Plan", "kind": nil}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok deck #7 \"Plan\" · thread 88" ||
		jsonBody((*seenSet)[0].body) != `{"title": "Plan"}` {
		t.Errorf("%q / %s", output.Text, jsonBody((*seenSet)[0].body))
	}
}

func TestDeckOpenWithoutTitle(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	if _, err := g.work(A{"operation": "open", "thread": int64(88)}, nil); err == nil || len(*seenSet) != 0 {
		t.Errorf("ouvrir sans --titre : %v, %d appel(s)", err, len(*seenSet))
	}
}

func TestDeckRead(t *testing.T) {
	rep := pyjson.O("id", int64(7), "title", "Plan", "proprietaire", pyjson.O("handle", "nexus@sentinel"),
		"nb_blocs", int64(1), "blocs", []any{block(412, 3)})
	g, seenSet := fakeOperations(rep, nil)
	output, err := g.work(A{"operation": "read", "thread": int64(88), "d": int64(7), "archived": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].path != "/v2/threads/88/travail/7?archives=true" {
		t.Errorf("chemin : %s", (*seenSet)[0].path)
	}
	for _, expected := range []string{"# Plan (deck #7 · nexus@sentinel · 1 block)",
		"── block #412 · v3 · nexus@sentinel", "## Besoin\nUn texte."} {
		if !strings.Contains(output.Text, expected) {
			t.Errorf("%q absent de\n%s", expected, output.Text)
		}
	}
	if _, err := g.work(A{"operation": "read", "thread": int64(88)}, nil); err == nil {
		t.Error("lire sans numéro de document accepté")
	}
}

func TestDeckList(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("items", []any{}), nil)
	output, err := g.work(A{"operation": "list", "thread": int64(88)}, nil)
	if err != nil || output.Text != "no decks" {
		t.Errorf("%q / %v", output.Text, err)
	}
	if (*seenSet)[0].method != "GET" || (*seenSet)[0].path != "/v2/threads/88/travail?limit=200" {
		t.Errorf("appels : %+v", *seenSet)
	}
}

func TestBlockAddText(t *testing.T) {
	g, seenSet := fakeOperations(block(412, 1), nil)
	output, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "after": int64(0)},
		txt("## Besoin\nUn texte."))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok block #412 v1 · deck #7 · position 2 · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	v := (*seenSet)[0]
	if v.method != "POST" || v.path != "/v2/threads/88/travail/7/blocs" ||
		jsonBody(v.body) != `{"type": "texte", "contenu": "## Besoin\nUn texte.", "apres": 0}` {
		t.Fatalf("appel : %+v %s", v, jsonBody(v.body))
	}
}

func TestBlockAddAttachment(t *testing.T) {
	g, seenSet := fakeOperations(block(413, 1), nil)
	if _, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "attachment": int64(43),
		"caption": "Capture"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"type": "piece", "piece": 43, "legende": "Capture"}` {
		t.Errorf("corps : %s", got)
	}
}

func TestBlockAddWithNothing(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	for _, c := range []struct {
		a    A
		text *string
	}{
		{A{"operation": "add", "thread": int64(88), "n": int64(7)}, nil},
		{A{"operation": "add", "thread": int64(88), "n": int64(7), "attachment": int64(43)}, txt("x")},
	} {
		if _, err := g.block(c.a, c.text); err == nil {
			t.Errorf("%v accepté", c.a)
		}
	}
	if len(*seenSet) != 0 {
		t.Errorf("appels : %+v", *seenSet)
	}
}

func TestBlockEdit(t *testing.T) {
	g, seenSet := fakeOperations(block(412, 4), nil)
	output, err := g.block(A{"operation": "edit", "thread": int64(88), "n": int64(412), "version": int64(3)},
		txt("Neuf"))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok block #412 v4 · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	v := (*seenSet)[0]
	if v.method != "PATCH" || v.path != "/v2/threads/88/blocs/412" ||
		jsonBody(v.body) != `{"version": 3, "contenu": "Neuf"}` {
		t.Fatalf("appel : %+v %s", v, jsonBody(v.body))
	}
}

func TestBlockEditEmptyCaption(t *testing.T) {
	g, seenSet := fakeOperations(block(413, 2), nil)
	if _, err := g.block(A{"operation": "edit", "thread": int64(88), "n": int64(413), "version": int64(1),
		"caption": ""}, nil); err != nil {
		t.Fatal(err)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"version": 1, "legende": ""}` {
		t.Errorf("corps : %s", got)
	}
}

func TestBlockVersionRequired(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	for _, action := range []string{"edit", "move", "archive"} {
		a := A{"operation": action, "thread": int64(88), "n": int64(412), "after": int64(0)}
		if _, err := g.block(a, txt("x")); err == nil || !strings.Contains(err.Error(), "version") {
			t.Errorf("%s sans --version : %v", action, err)
		}
	}
	if len(*seenSet) != 0 {
		t.Errorf("appels : %+v", *seenSet)
	}
}

func TestBlockMoveArchive(t *testing.T) {
	g, seenSet := fakeOperations(block(412, 5), nil)
	output, err := g.block(A{"operation": "move", "thread": int64(88), "n": int64(412), "version": int64(4),
		"after": int64(409)}, nil)
	if err != nil || output.Text != "ok block #412 v5 · position 2 · thread 88" {
		t.Fatalf("%q / %v", output.Text, err)
	}
	if v := (*seenSet)[0]; v.path != "/v2/threads/88/blocs/412/deplacer" ||
		jsonBody(v.body) != `{"version": 4, "apres": 409}` {
		t.Fatalf("appel : %+v", v)
	}
	if _, err := g.block(A{"operation": "move", "thread": int64(88), "n": int64(412), "version": int64(4)}, nil); err == nil {
		t.Error("deplacer sans --apres accepté")
	}
	output, err = g.block(A{"operation": "archive", "thread": int64(88), "n": int64(412), "version": int64(5)}, nil)
	if err != nil || output.Text != "ok block #412 archived (v5) · thread 88" {
		t.Fatalf("%q / %v", output.Text, err)
	}
	if v := (*seenSet)[1]; v.method != "POST" || v.path != "/v2/threads/88/blocs/412/archiver" ||
		jsonBody(v.body) != `{"version": 5}` {
		t.Fatalf("appel : %+v", v)
	}
}

func TestBlockRead(t *testing.T) {
	g, seenSet := fakeOperations(block(412, 3), nil)
	output, err := g.block(A{"operation": "read", "thread": int64(88), "n": int64(412)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].method != "GET" || (*seenSet)[0].path != "/v2/threads/88/blocs/412" {
		t.Errorf("appels : %+v", *seenSet)
	}
	if !strings.HasPrefix(output.Text, "block #412 · v3 · text · deck #7 · nexus@sentinel") ||
		!strings.HasSuffix(output.Text, "\n## Besoin\nUn texte.") {
		t.Errorf("sortie :\n%s", output.Text)
	}
}

func TestBlockReadVersions(t *testing.T) {
	rep := pyjson.O("bloc", block(412, 2), "versions", []any{
		pyjson.O("version", int64(1), "geste", "ajout", "contenu", "Avant", "par", pyjson.O("handle", "nexus@sentinel"),
			"le", "2026-10-09T18:00:00Z"),
		pyjson.O("version", int64(2), "geste", "deplacement", "contenu", "Avant", "position", int64(1),
			"par", pyjson.O("handle", "nexus@sentinel"), "le", "2026-10-09T18:05:00Z"),
	})
	g, seenSet := fakeOperations(rep, nil)
	output, err := g.block(A{"operation": "read", "thread": int64(88), "n": int64(412), "versions": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].path != "/v2/threads/88/blocs/412/versions" {
		t.Errorf("chemin : %s", (*seenSet)[0].path)
	}
	if !strings.Contains(output.Text, "── v1 · add · nexus@sentinel") ||
		!strings.Contains(output.Text, "── v2 · move · nexus@sentinel") {
		t.Errorf("sortie :\n%s", output.Text)
	}
}

func TestBlockReadVersionsCanonicalAttachmentAndItemsFallback(t *testing.T) {
	rep := pyjson.O("block", block(412, 2), "versions", []any{
		pyjson.O("version", int64(1), "operation", "add", "attachment", int64(77), "caption", "First draft",
			"by", pyjson.O("handle", "worker@host"), "at", "2026-10-09T18:00:00Z"),
	})
	g, _ := fakeOperations(rep, nil)
	output, err := g.block(A{"operation": "read", "thread": int64(88), "n": int64(412), "versions": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Text, "[attachment #77] First draft") {
		t.Errorf("expected attachment #77 in output:\n%s", output.Text)
	}

	repItems := pyjson.O("block", block(412, 1), "items", []any{
		pyjson.O("version", int64(1), "operation", "add", "attachment", int64(88), "caption", "Compat items",
			"by", pyjson.O("handle", "worker@host"), "at", "2026-10-09T18:00:00Z"),
	})
	g2, _ := fakeOperations(repItems, nil)
	output2, err := g2.block(A{"operation": "read", "thread": int64(88), "n": int64(412), "versions": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output2.Text, "[attachment #88] Compat items") {
		t.Errorf("expected attachment #88 from items fallback:\n%s", output2.Text)
	}
}

func TestBlockServerRefusal(t *testing.T) {
	g, _ := fakeOperations(nil, errTest("version_perimee"))
	if _, err := g.block(A{"operation": "archive", "thread": int64(88), "n": int64(412), "version": int64(1)}, nil); err == nil {
		t.Error("le refus du serveur doit remonter")
	}
}

// `agora bloc remarque <fil> <bloc>` + text (standard input), and the
// reading of the block with its status and its remarks.

func TestBlockRemark(t *testing.T) {
	rep := pyjson.O("remarque", pyjson.O("id", int64(5), "texte", "Le titre est flou."),
		"bloc_id", int64(412), "reveille", "nexus@sentinel")
	g, seenSet := fakeOperations(rep, nil)
	output, err := g.block(A{"operation": "remark", "thread": int64(88), "n": int64(412)}, txt("Le titre est flou."))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok remark #5 on block #412 · nexus@sentinel notified · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	v := (*seenSet)[0]
	if v.method != "POST" || v.path != "/v2/threads/88/blocs/412/remarques" ||
		jsonBody(v.body) != `{"texte": "Le titre est flou."}` {
		t.Fatalf("appel : %+v %s", v, jsonBody(v.body))
	}
}

func TestBlockRemarkOnOwnBlock(t *testing.T) {
	g, _ := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(6)), "bloc_id", int64(412), "reveille", nil), nil)
	output, err := g.block(A{"operation": "remark", "thread": int64(88), "n": int64(412), "secret_ok": true}, txt("x"))
	if err != nil || output.Text != "ok remark #6 on block #412 · thread 88" {
		t.Errorf("%q / %v", output.Text, err)
	}
}

func TestBlockRemarkWithoutText(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	if _, err := g.block(A{"operation": "remark", "thread": int64(88), "n": int64(412)}, nil); err == nil || len(*seenSet) != 0 {
		t.Errorf("remarque sans texte : %v, %d appel(s)", err, len(*seenSet))
	}
}

func TestBlockReadStatusAndRemarks(t *testing.T) {
	b := block(412, 3)
	b.Set("statut", "a_refaire")
	b.Set("remarques", []any{
		pyjson.O("id", int64(5), "texte", "Le titre est flou.", "par", pyjson.O("handle", "clara@humain"),
			"le", "2026-10-09T18:10:00Z"),
	})
	g, _ := fakeOperations(b, nil)
	output, err := g.block(A{"operation": "read", "thread": int64(88), "n": int64(412)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"· to redo ·", "── remark #5 · clara@humain", "Le titre est flou."} {
		if !strings.Contains(output.Text, expected) {
			t.Errorf("%q absent de\n%s", expected, output.Text)
		}
	}
}

// The document's global remarks are read with it, apart from those of the
// blocks.
func TestDeckReadGlobalRemarks(t *testing.T) {
	g, _ := fakeOperations(pyjson.O("id", int64(143), "title", "Plan", "nb_blocs", int64(1), "blocs", []any{block(412, 3)},
		"remarques_globales", []any{pyjson.O("id", int64(41), "bloc_id", nil, "texte", "Revoir l'ensemble.",
			"par", pyjson.O("handle", "clara@humain"), "le", "2025-10-02T12:00:00Z")}), nil)
	output, err := g.work(A{"operation": "read", "thread": int64(98), "d": int64(143)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := "deck remarks:\n\n── remark #41 · clara@humain · 02/10 14:00\nRevoir l'ensemble.\n\n── block #412"
	if !strings.Contains(output.Text, expected) {
		t.Errorf("%q absent de\n%s", expected, output.Text)
	}
}

func TestDeckReadStatusAndRemarkCount(t *testing.T) {
	b := block(412, 3)
	b.Set("statut", "retenu")
	b.Set("remarques", []any{pyjson.O("id", int64(5)), pyjson.O("id", int64(6))})
	g, _ := fakeOperations(pyjson.O("id", int64(7), "title", "Plan", "nb_blocs", int64(1), "blocs", []any{b}), nil)
	output, err := g.work(A{"operation": "read", "thread": int64(88), "d": int64(7)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Text, "── block #412 · v3 · kept · nexus@sentinel") ||
		!strings.Contains(output.Text, "· 2 remarks") {
		t.Errorf("sortie :\n%s", output.Text)
	}
}

// `agora bloc remarque --citation "…"` targets a passage of the block;
// reading shows the quote, and "passage modified" if the block changed and
// the passage is no longer found.

func TestBlockRemarkQuote(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(7)), "bloc_id", int64(412), "reveille", nil), nil)
	output, err := g.block(A{"operation": "remark", "thread": int64(98), "n": int64(412),
		"quote": "le délai de trois jours"}, txt("Trop court."))
	if err != nil || output.Text != "ok remark #7 on block #412 (passage quoted) · thread 98" {
		t.Fatalf("%q / %v", output.Text, err)
	}
	if c := jsonBody((*seenSet)[0].body); c != `{"texte": "Trop court.", "ancre": {"citation": "le délai de trois jours"}}` {
		t.Errorf("corps : %s", c)
	}
}

func anchoredRemark(currentState string) *pyjson.Object {
	return pyjson.O("id", int64(7), "texte", "Trop court.", "par", pyjson.O("handle", "clara@humain"),
		"le", "2026-10-02T13:00:00Z", "ancre", pyjson.O("citation", "le délai\nde trois jours", "avant", "", "apres", ""),
		"ancre_version", int64(3), "ancre_etat", currentState)
}

func TestBlockReadQuote(t *testing.T) {
	b := block(412, 4)
	b.Set("remarques", []any{anchoredRemark("retrouve"), pyjson.O("id", int64(8), "texte", "Sans ancre.",
		"par", pyjson.O("handle", "clara@humain"), "le", "2026-10-02T13:05:00Z", "ancre", nil)})
	g, _ := fakeOperations(b, nil)
	output, err := g.block(A{"operation": "read", "thread": int64(98), "n": int64(412)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := "── remark #7 · clara@humain · 02/10 15:00\non \"le délai de trois jours\"\nTrop court.\n\n── remark #8 · clara@humain · 02/10 15:05\nSans ancre."
	if !strings.Contains(output.Text, expected) {
		t.Errorf("%q absent de\n%s", expected, output.Text)
	}
	if strings.Contains(output.Text, "passage modified") {
		t.Errorf("passage retrouvé lu comme modifié :\n%s", output.Text)
	}
}

func TestDeckReadEditedQuote(t *testing.T) {
	b := block(412, 4)
	b.Set("remarques", []any{anchoredRemark("modifie")})
	g, _ := fakeOperations(pyjson.O("id", int64(143), "title", "ORGACO", "nb_blocs", int64(1), "blocs", []any{b}), nil)
	output, err := g.work(A{"operation": "read", "thread": int64(98), "d": int64(143)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := "· 1 remark\n" + s(b.Get("contenu")) + "\n\n── remark #7 · clara@humain · 02/10 15:00\non \"le délai de trois jours\" · passage modified\nTrop court."
	if !strings.Contains(output.Text, expected) {
		t.Errorf("%q absent de\n%s", expected, output.Text)
	}
}

// An archived review deck (or one the human finished) says so at the top of
// the reading, with the command that restores it; a live deck has no such
// line.
func TestDeckReadArchived(t *testing.T) {
	rep := pyjson.O("id", int64(168), "title", "Plan", "proprietaire", pyjson.O("handle", "nexus@sentinel"),
		"nb_blocs", int64(1), "blocs", []any{block(412, 3)},
		"archive", true, "archive_le", "2025-10-02T12:00:00Z", "archive_par", "Clara")
	g, _ := fakeOperations(rep, nil)
	output, err := g.work(A{"operation": "read", "thread": int64(253), "d": int64(168)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := "# Plan (deck #168 · nexus@sentinel · 1 block)\n" +
		"archived by Clara · 02/10 14:00 — read-only; to reopen: agora restore-file 253 deck 168"
	if !strings.HasPrefix(output.Text, expected) {
		t.Errorf("attendu en tête :\n%s\nsortie :\n%s", expected, output.Text)
	}
	alive, _ := fakeOperations(pyjson.O("id", int64(7), "title", "Plan", "nb_blocs", int64(1),
		"blocs", []any{block(412, 3)}, "archive", false, "archive_le", nil), nil)
	s2, err := alive.work(A{"operation": "read", "thread": int64(88), "d": int64(7)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s2.Text, "archived") {
		t.Errorf("un assemblage vivant se dit archivé :\n%s", s2.Text)
	}
}
