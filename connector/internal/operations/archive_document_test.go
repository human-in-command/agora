package operations

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// Archiving and restoring a whole document. A GET says the state, a POST
// without a body does the operation. Already in the targeted state: one
// line, the POST leaves anyway (the server returns 200 without writing
// anything).

func responses(rs ...any) (*Operations, *[]recordedCall) {
	seenSet := &[]recordedCall{}
	i := 0
	g := &Operations{call: v3fake.Call(nil, func(m, c string, body any) (any, error) {
		*seenSet = append(*seenSet, recordedCall{m, c, body})
		r := rs[i]
		i++
		if err, ok := r.(error); ok {
			return nil, err
		}
		return r, nil
	})}
	return g, seenSet
}

func archivedDoc(title string, archive string) *pyjson.Object {
	var le any
	if archive != "" {
		le = archive
	}
	return pyjson.O("id", int64(41), "title", title, "archive_le", le)
}

func TestArchiveDocument(t *testing.T) {
	g, seenSet := responses(archivedDoc("Compte rendu", ""), archivedDoc("Compte rendu", "2026-10-09T22:00:00Z"))
	output, err := g.archiveDoc(A{"thread": int64(88), "kind": "document", "n": int64(41)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "\"Compte rendu\" archived" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 2 || (*seenSet)[0].method != "GET" || (*seenSet)[0].path != "/v2/threads/88/documents/41" {
		t.Fatalf("lecture : %+v", *seenSet)
	}
	if (*seenSet)[1].method != "POST" || (*seenSet)[1].path != "/v2/threads/88/documents/41/archiver" || (*seenSet)[1].body != nil {
		t.Fatalf("archivage : %+v", (*seenSet)[1])
	}
}

func TestArchiveDocumentAlready(t *testing.T) {
	le := "2026-10-09T22:00:00Z"
	g, seenSet := responses(archivedDoc("Compte rendu", le), archivedDoc("Compte rendu", le))
	output, err := g.archiveDoc(A{"thread": int64(88), "kind": "document", "n": int64(41)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "already archived" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 2 || (*seenSet)[1].path != "/v2/threads/88/documents/41/archiver" {
		t.Fatalf("le POST part quand même : %+v", *seenSet)
	}
}

func TestArchiveDeck(t *testing.T) {
	g, seenSet := responses(archivedDoc("Plan", ""), archivedDoc("Plan", "2026-10-09T22:00:00Z"))
	output, err := g.archiveDoc(A{"thread": int64(88), "kind": "deck", "n": int64(7)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "\"Plan\" archived" {
		t.Errorf("sortie : %q", output.Text)
	}
	if (*seenSet)[1].path != "/v2/threads/88/travail/7/archiver" || (*seenSet)[1].body != nil {
		t.Fatalf("archivage : %+v", (*seenSet)[1])
	}
}

func TestRestoreDocument(t *testing.T) {
	g, seenSet := responses(archivedDoc("Compte rendu", "2026-10-09T22:00:00Z"), archivedDoc("Compte rendu", ""))
	output, err := g.restoreDoc(A{"thread": int64(88), "kind": "document", "n": int64(41)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "\"Compte rendu\" restored" {
		t.Errorf("sortie : %q", output.Text)
	}
	if (*seenSet)[1].method != "POST" || (*seenSet)[1].path != "/v2/threads/88/documents/41/restaurer" || (*seenSet)[1].body != nil {
		t.Fatalf("restauration : %+v", (*seenSet)[1])
	}
}

func TestRestoreDocumentAlready(t *testing.T) {
	g, _ := responses(archivedDoc("Compte rendu", ""), archivedDoc("Compte rendu", ""))
	output, err := g.restoreDoc(A{"thread": int64(88), "kind": "deck", "n": int64(7)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "already restored" {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestArchiveRefusalBeforeSend(t *testing.T) {
	g, seenSet := responses(errTest("inconnu"))
	if _, err := g.archiveDoc(A{"thread": int64(88), "kind": "document", "n": int64(41)}, nil); err == nil {
		t.Fatal("le refus de la lecture doit remonter")
	}
	if len(*seenSet) != 1 {
		t.Fatalf("pas de POST après un refus : %+v", *seenSet)
	}
}

func TestDocumentsArchiveMark(t *testing.T) {
	items := pyjson.O("items", []any{
		pyjson.O("id", int64(12), "title", "Compte rendu", "author", pyjson.O("handle", "nexus@sentinel"),
			"created_at", "2026-10-09T18:05:00Z", "archive_le", "2026-10-09T22:00:00Z"),
		pyjson.O("id", int64(13), "title", "Vivant", "author", pyjson.O("handle", "nexus@sentinel"),
			"created_at", "2026-10-09T18:06:00Z", "archive_le", nil),
	})
	g, seenSet := fakeOperations(items, nil)
	output, err := g.documents(A{"thread": int64(88), "no_archived": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].path != "/v2/threads/88/documents?limit=200&archives=0" {
		t.Errorf("chemin : %s", (*seenSet)[0].path)
	}
	lines := strings.Split(output.Text, "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "\"Compte rendu\" (archived)") || strings.Contains(lines[1], "(archived)") {
		t.Errorf("lignes : %#v", lines)
	}
}

func TestDeckListArchived(t *testing.T) {
	items := pyjson.O("items", []any{
		pyjson.O("id", int64(7), "title", "Plan", "proprietaire", pyjson.O("handle", "nexus@sentinel"),
			"nb_blocs", int64(3), "modifie_le", "2026-10-09T18:05:00Z", "archive_le", "2026-10-09T22:00:00Z"),
	})
	g, seenSet := fakeOperations(items, nil)
	output, err := g.work(A{"operation": "list", "thread": int64(88), "no_archived": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].path != "/v2/threads/88/travail?limit=200&archives=0" {
		t.Errorf("chemin : %s", (*seenSet)[0].path)
	}
	if !strings.Contains(output.Text, "\"Plan\" (archived)") {
		t.Errorf("sortie : %q", output.Text)
	}
}
