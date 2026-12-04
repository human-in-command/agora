package operations

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// `agora bloc ajouter <fil> <doc> --fichier <chemin>` drops the file
// directly in the document (route .../travail/<doc>/fichiers, raw body),
// without a message in the thread. Neither server nor socket: the deposit is
// an injected function.

func fileOperations(t *testing.T, rep any) (*Operations, *[]seenSend, *[]seenCall) {
	t.Helper()
	sends, calls := &[]seenSend{}, &[]seenCall{}
	g := &Operations{
		depositFile: v3fake.Deposit(t, func(path string, bytesList []byte) (any, error) {
			*sends = append(*sends, seenSend{path, bytesList})
			return rep, nil
		}),
		call: v3fake.Call(t, func(method, path string, body any) (any, error) {
			*calls = append(*calls, seenCall{method, path, body})
			return nil, nil
		}),
	}
	return g, sends, calls
}

func fileResponse(grouped bool) *pyjson.Object {
	b := block(414, 1)
	b.Set("type", "piece")
	b.Set("contenu", nil)
	b.Set("piece", pyjson.O("id", int64(90), "nom", "écran avant.png", "type", "image/png",
		"taille", int64(245760), "supprimee", false))
	return pyjson.O("bloc", b, "ligne", pyjson.O("id", int64(9500), "regroupee", grouped))
}

func TestBlockAddFile(t *testing.T) {
	g, sends, calls := fileOperations(t, fileResponse(false))
	path := testFilePath(t, "écran avant.png", "\x89PNG\r\n\x1a\nxx")
	output, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "file": path,
		"caption": "L'écran avant", "after": int64(412)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 || len(*sends) != 1 {
		t.Fatalf("appels %+v, envois %d", *calls, len(*sends))
	}
	e := (*sends)[0]
	want := "/v2/threads/88/travail/7/fichiers?nom=%C3%A9cran+avant.png&legende=L%27%C3%A9cran+avant&apres=412"
	if e.path != want {
		t.Errorf("chemin\n got %s\nwant %s", e.path, want)
	}
	if string(e.bytesList) != "\x89PNG\r\n\x1a\nxx" {
		t.Errorf("octets : %q", e.bytesList)
	}
	expected := "ok block #414 v1 · file #90 écran avant.png · 240 KB · deck #7 · position 2 · thread 88 (thread line #9500)"
	if output.Text != expected {
		t.Errorf("sortie\n got %q\nwant %q", output.Text, expected)
	}
}

func TestBlockAddFileGrouped(t *testing.T) {
	g, _, _ := fileOperations(t, fileResponse(true))
	path := testFilePath(t, "a.png", "\x89PNG")
	output, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "file": path,
		"secret_ok": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(output.Text, "(thread line #9500, grouped)") {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestBlockAddFileExclusive(t *testing.T) {
	g, sends, calls := fileOperations(t, nil)
	path := testFilePath(t, "a.png", "\x89PNG")
	for _, c := range []struct {
		a    A
		text *string
	}{
		{A{"operation": "add", "thread": int64(88), "n": int64(7), "file": path, "attachment": int64(43)}, nil},
		{A{"operation": "add", "thread": int64(88), "n": int64(7), "file": path}, txt("du texte")},
	} {
		if _, err := g.block(c.a, c.text); err == nil {
			t.Errorf("%v accepté", c.a)
		}
	}
	if len(*sends)+len(*calls) != 0 {
		t.Errorf("envoyé malgré le refus : %d dépôts, %d appels", len(*sends), len(*calls))
	}
}

func TestBlockAddFileNotFound(t *testing.T) {
	g, sends, _ := fileOperations(t, nil)
	_, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7),
		"file": testFilePath(t, "a.png", "x") + ".absent"}, nil)
	if err == nil || len(*sends) != 0 {
		t.Errorf("fichier absent : %v, %d dépôt(s)", err, len(*sends))
	}
}
