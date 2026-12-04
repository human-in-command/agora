package operations

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// Sections (`bloc ajouter --section`, "══ section" reading), `bloc deplacer
// --avec-blocs`, `bloc restaurer`, `travail lire --section`. `travail ouvrir
// --choix --reprise`.

func section(id int64) *pyjson.Object {
	return pyjson.O("id", id, "document_id", int64(7), "thread_id", int64(88), "position", int64(1),
		"type", "section", "contenu", "## Contexte\n\nAvant de trancher.", "titre", "Contexte",
		"description", "Avant de trancher.", "statut", nil, "version", int64(1),
		"proprietaire", pyjson.O("handle", "nexus@sentinel"), "archive", false)
}

func TestBlockAddSection(t *testing.T) {
	g, seenSet := fakeOperations(section(414), nil)
	output, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "section": "Contexte",
		"after": int64(0)}, txt("Avant de trancher.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok section #414 v1 · deck #7 · position 1 · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"type": "section", "contenu": "## Contexte\n\nAvant de trancher.", "apres": 0}` {
		t.Errorf("corps : %s", got)
	}
}

func TestBlockAddSectionWithoutDescription(t *testing.T) {
	g, seenSet := fakeOperations(section(414), nil)
	if _, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "section": "Contexte"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"type": "section", "contenu": "## Contexte"}` {
		t.Errorf("corps : %s", got)
	}
}

func TestBlockAddSectionRefusal(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	// --section carries an attachment (--fichier or --piece), not both.
	for _, a := range []A{
		{"operation": "add", "thread": int64(88), "n": int64(7), "section": "T", "file": "x.png", "attachment": int64(43)},
		{"operation": "add", "thread": int64(88), "n": int64(7), "file": "x.png", "attachment": int64(43)},
	} {
		if _, err := g.block(a, nil); err == nil {
			t.Errorf("%v accepté", a)
		}
	}
	if len(*seenSet) != 0 {
		t.Errorf("appels : %+v", *seenSet)
	}
}

// The attachment a section carries. With --piece already attached, the body
// of the addition carries it; with --fichier, it is first dropped in the
// thread (same route as agora joindre), then the section embeds it.
func TestBlockAddSectionAttachment(t *testing.T) {
	g, seenSet := fakeOperations(section(415), nil)
	output, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "section": "Contexte",
		"attachment": int64(90), "caption": "L'écran avant"}, txt("Ce qui encadre le choix.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok section #415 v1 · deck #7 · position 1 · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"type": "section", "contenu": "## Contexte\n\nCe qui encadre le choix.", "piece": 90, "legende": "L'écran avant"}` {
		t.Errorf("corps : %s", got)
	}
}

func TestBlockAddSectionFile(t *testing.T) {
	sends, calls := &[]seenSend{}, &[]seenCall{}
	attachment := pyjson.O("piece", pyjson.O("id", int64(91), "nom", "avant.png", "type", "image/png",
		"taille", int64(245760)))
	renderedOne := section(415)
	renderedOne.Set("piece", pyjson.O("id", int64(91), "nom", "avant.png", "type", "image/png",
		"taille", int64(245760), "supprimee", false))
	renderedOne.Set("legende", "L'écran avant")
	g := &Operations{
		depositFile: v3fake.Deposit(t, func(path string, bytesList []byte) (any, error) {
			*sends = append(*sends, seenSend{path, bytesList})
			return attachment, nil
		}),
		call: v3fake.Call(t, func(method, path string, body any) (any, error) {
			*calls = append(*calls, seenCall{method, path, body})
			return renderedOne, nil
		}),
	}
	path := testFilePath(t, "avant.png", "\x89PNG\r\n\x1a\nxx")
	output, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "section": "Contexte",
		"file": path, "caption": "L'écran avant"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(*sends) != 1 {
		t.Fatalf("dépôts : %+v", *sends)
	}
	if want := "/v2/threads/88/pieces?nom=avant.png"; (*sends)[0].path != want {
		t.Errorf("dépôt : %s", (*sends)[0].path)
	}
	if len(*calls) != 1 {
		t.Fatalf("appels : %+v", *calls)
	}
	v := (*calls)[0]
	if v.path != "/v2/threads/88/travail/7/blocs" ||
		jsonBody(v.body) != `{"type": "section", "contenu": "## Contexte", "piece": 91, "legende": "L'écran avant"}` {
		t.Errorf("appel : %s %s", v.path, jsonBody(v.body))
	}
	if output.Text != "ok section #415 v1 · file #91 avant.png · 240 KB · deck #7 · position 1 · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestDeckReadSectionAttachment(t *testing.T) {
	sec := section(414)
	sec.Set("piece", pyjson.O("id", int64(90), "nom", "avant.png", "type", "image/png",
		"taille", int64(245760), "supprimee", false))
	sec.Set("legende", "L'écran avant")
	rep := pyjson.O("id", int64(9), "title", "Thème", "proprietaire", pyjson.O("handle", "nexus@sentinel"),
		"nb_blocs", int64(1), "blocs", []any{sec})
	g, _ := fakeOperations(rep, nil)
	output, err := g.work(A{"operation": "read", "thread": int64(88), "d": int64(9)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Text, "══ section #414 · Contexte · v1 · nexus@sentinel\nAvant de trancher.\n[attachment #90 · avant.png · image/png] L'écran avant") {
		t.Errorf("section à pièce absente de\n%s", output.Text)
	}
}

func TestBlockMoveWithBlocks(t *testing.T) {
	g, seenSet := fakeOperations(section(414), nil)
	if _, err := g.block(A{"operation": "move", "thread": int64(88), "n": int64(414), "version": int64(1),
		"after": int64(420), "with_blocks": true}, nil); err != nil {
		t.Fatal(err)
	}
	v := (*seenSet)[0]
	if v.path != "/v2/threads/88/blocs/414/deplacer" ||
		jsonBody(v.body) != `{"version": 1, "apres": 420, "avec_blocs": true}` {
		t.Errorf("appel : %+v %s", v, jsonBody(v.body))
	}
}

func TestBlockRestore(t *testing.T) {
	g, seenSet := fakeOperations(block(412, 7), nil)
	output, err := g.block(A{"operation": "restore", "thread": int64(88), "n": int64(412), "version": int64(6)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok block #412 restored (v7) · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	v := (*seenSet)[0]
	if v.method != "POST" || v.path != "/v2/threads/88/blocs/412/restaurer" ||
		jsonBody(v.body) != `{"version": 6}` {
		t.Errorf("appel : %+v %s", v, jsonBody(v.body))
	}
	if _, err := g.block(A{"operation": "restore", "thread": int64(88), "n": int64(412)}, nil); err == nil ||
		!strings.Contains(err.Error(), "version") {
		t.Errorf("restaurer sans --version : %v", err)
	}
}

func TestDeckReadSections(t *testing.T) {
	b := block(415, 2)
	b.Set("statut", "je_ne_sais_pas")
	rep := pyjson.O("id", int64(9), "title", "Thème", "proprietaire", pyjson.O("handle", "nexus@sentinel"),
		"nb_blocs", int64(2), "choix", []any{
			pyjson.O("cle", "oui", "libelle", "Oui", "reprise", false),
			pyjson.O("cle", "je_ne_sais_pas", "libelle", "Je ne sais pas", "reprise", false)},
		"blocs", []any{section(414), b})
	g, seenSet := fakeOperations(rep, nil)
	output, err := g.work(A{"operation": "read", "thread": int64(88), "d": int64(9), "section": int64(414)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].path != "/v2/threads/88/travail/9?section=414" {
		t.Errorf("chemin : %s", (*seenSet)[0].path)
	}
	for _, expected := range []string{"choices: Oui · Je ne sais pas",
		"══ section #414 · Contexte · v1 · nexus@sentinel\nAvant de trancher.",
		"── block #415 · v2 · je ne sais pas · nexus@sentinel"} {
		if !strings.Contains(output.Text, expected) {
			t.Errorf("%q absent de\n%s", expected, output.Text)
		}
	}
}

func TestDeckOpenChoices(t *testing.T) {
	rep := pyjson.O("id", int64(9), "title", "Thème", "nature", "trancher", "choix", []any{
		pyjson.O("cle", "oui", "libelle", "Oui"), pyjson.O("cle", "non", "libelle", "Non"),
		pyjson.O("cle", "je_ne_sais_pas", "libelle", "Je ne sais pas")})
	g, seenSet := fakeOperations(rep, nil)
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Thème",
		"choice": "Oui | Non|Je ne sais pas", "resume": "Non"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok deck #9 \"Thème\" · choices Oui / Non / Je ne sais pas · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"title": "Thème", "choix": ["Oui", {"libelle": "Non", "reprise": true}, "Je ne sais pas"]}` {
		t.Errorf("corps : %s", got)
	}
}

func TestDeckOpenResumeOnly(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	for _, a := range []A{
		{"operation": "open", "thread": int64(88), "title": "T", "resume": "Non"},
		{"operation": "open", "thread": int64(88), "title": "T", "choice": "Oui|Non", "resume": "Peut-être"},
	} {
		if _, err := g.work(a, nil); err == nil {
			t.Errorf("%v accepté", a)
		}
	}
	if len(*seenSet) != 0 {
		t.Errorf("appels : %+v", *seenSet)
	}
}
