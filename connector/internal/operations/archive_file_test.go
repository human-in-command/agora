package operations

import (
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// Nothing is erased. `archiver-depot` and `restaurer-depot` (document or
// attachment), `masquer` and `demasquer` (message); the old names
// `supprimer-depot` and `supprimer` archive and hide.

func TestArchiveFileAttachment(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(13), "nom", "rapport.docx", "deja", false), nil)
	output, err := g.archiveFile(A{"thread": int64(88), "kind": "attachment", "n": int64(13)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "attachment \"rapport.docx\" archived" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 1 || (*seenSet)[0].method != "POST" || (*seenSet)[0].path != "/v2/threads/88/pieces/13/archiver" {
		t.Fatalf("appels : %+v", *seenSet)
	}
	if (*seenSet)[0].body != nil {
		t.Errorf("un POST sans corps, reçu %v", (*seenSet)[0].body)
	}
}

func TestRestoreFileAttachmentAlready(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(13), "nom", "rapport.docx", "deja", true), nil)
	output, err := g.restoreFile(A{"thread": int64(88), "kind": "attachment", "n": int64(13)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "already restored" || (*seenSet)[0].path != "/v2/threads/88/pieces/13/restaurer" {
		t.Errorf("sortie : %q, appels : %+v", output.Text, *seenSet)
	}
}

func TestArchiveFileDocument(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(41), "title", "Compte rendu"), nil)
	output, err := g.archiveFile(A{"thread": int64(88), "kind": "document", "n": int64(41)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "\"Compte rendu\" archived" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 2 || (*seenSet)[1].method != "POST" || (*seenSet)[1].path != "/v2/threads/88/documents/41/archiver" {
		t.Fatalf("appels : %+v", *seenSet)
	}
}

func TestDeleteFileArchived(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(13), "nom", "rapport.docx"), nil)
	if _, err := Table["delete-file"](g, A{"thread": int64(88), "kind": "attachment", "n": int64(13)}, nil); err != nil {
		t.Fatal(err)
	}
	for _, v := range *seenSet {
		if v.method == "DELETE" {
			t.Fatalf("l'ancien nom n'efface plus : %+v", *seenSet)
		}
	}
	if (*seenSet)[0].path != "/v2/threads/88/pieces/13/archiver" {
		t.Errorf("appels : %+v", *seenSet)
	}
}

func TestArchiveFileServerRefusal(t *testing.T) {
	g, _ := fakeOperations(nil, errTest("pas_deposant"))
	if _, err := g.archiveFile(A{"thread": int64(1), "kind": "attachment", "n": int64(2)}, nil); err == nil {
		t.Error("le refus du serveur doit remonter")
	}
}

func TestHideAndUnhide(t *testing.T) {
	for _, c := range []struct{ name, path, text string }{
		{"masquer", "/v2/threads/88/messages/7741/masquer", "ok #7741 hidden · thread 88"},
		{"supprimer", "/v2/threads/88/messages/7741/masquer", "ok #7741 hidden · thread 88"},
		{"demasquer", "/v2/threads/88/messages/7741/demasquer", "ok #7741 unhidden · thread 88"},
	} {
		g, seenSet := fakeOperations(pyjson.O("id", int64(7741), "deja", false), nil)
		output, err := Table[grammar.ResolveName(c.name)](g, A{"thread": int64(88), "message": int64(7741), "reason": "r"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if output.Text != c.text {
			t.Errorf("%s : %q", c.name, output.Text)
		}
		if len(*seenSet) != 1 || (*seenSet)[0].method != "POST" || (*seenSet)[0].path != c.path || (*seenSet)[0].body != nil {
			t.Errorf("%s : appels %+v", c.name, *seenSet)
		}
	}
	g, _ := fakeOperations(pyjson.O("id", int64(7741), "deja", true), nil)
	if output, _ := g.hide(A{"thread": int64(88), "message": int64(7741)}, nil); output.Text != "ok #7741 hidden (already done) · thread 88" {
		t.Errorf("déjà : %q", output.Text)
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }
