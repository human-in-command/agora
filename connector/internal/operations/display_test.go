package operations

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// --affichage leaves with the send (body of deposer and travail ouvrir,
// parameter of joindre, whose body is the file); absent, it is not there:
// the server takes the agent's default. The output says "en grand" when the
// send is displayed so. `agora affichage` reads or sets the agent's default.

func TestDepositDisplay(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(41), "title", "Compte rendu", "affichage", "grand"), nil)
	output, err := g.deposit(A{"thread": int64(88), "title": "Compte rendu", "display": "large"}, txt("# CR"))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok document #41 \"Compte rendu\" · large · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	if jsonBody((*seenSet)[0].body) != `{"title": "Compte rendu", "content": "# CR", "affichage": "grand"}` {
		t.Errorf("corps : %s", jsonBody((*seenSet)[0].body))
	}
}

func TestDepositWithoutDisplay(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(41), "title", "CR", "affichage", "ligne"), nil)
	output, err := g.deposit(A{"thread": int64(88), "title": "CR"}, txt("x"))
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok document #41 \"CR\" · thread 88" ||
		jsonBody((*seenSet)[0].body) != `{"title": "CR", "content": "x"}` {
		t.Errorf("%q / %s", output.Text, jsonBody((*seenSet)[0].body))
	}
}

func TestDeckOpenDisplay(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(7), "title", "Plan", "affichage", "grand"), nil)
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Plan", "display": "large"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok deck #7 \"Plan\" · large · thread 88" ||
		jsonBody((*seenSet)[0].body) != `{"title": "Plan", "affichage": "grand"}` {
		t.Errorf("%q / %s", output.Text, jsonBody((*seenSet)[0].body))
	}
}

func TestAttachDisplay(t *testing.T) {
	rep := pyjson.O("piece", pyjson.O("id", int64(13), "nom", "a.png", "taille", int64(10), "type", "image/png"),
		"message", pyjson.O("id", int64(7740), "affichage", "grand"))
	var seen string
	g := &Operations{depositFile: v3fake.Deposit(t, func(path string, _ []byte) (any, error) {
		seen = path
		return rep, nil
	})}
	path := testFilePath(t, "a.png", "\x89PNG")
	output, err := g.joinPath(A{"thread": int64(88), "path": path, "display": "large"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(seen, "&affichage=grand") {
		t.Errorf("chemin : %q", seen)
	}
	if output.Text != "ok attachment #13 · a.png · 10 B · image/png · large · thread 88 (#7740)" {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestDisplayRead(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("affichage", "ligne"), nil)
	output, err := g.display(A{"value": nil}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "default display: inline" || (*seenSet)[0].method != "GET" ||
		(*seenSet)[0].path != "/v2/moi/affichage" {
		t.Errorf("%q / %+v", output.Text, *seenSet)
	}
}

func TestDisplaySet(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("affichage", "grand"), nil)
	output, err := g.display(A{"value": "large"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok default display: large" || (*seenSet)[0].method != "PUT" ||
		jsonBody((*seenSet)[0].body) != `{"affichage": "grand"}` {
		t.Errorf("%q / %+v", output.Text, *seenSet)
	}
}
