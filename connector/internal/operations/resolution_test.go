package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// "Resolved": `agora bloc resoudre|rouvrir <fil> <remarque>`, without a body
// and without --version; already in that state, the output says so. Reading
// marks a resolved remark "(résolue)".

func TestBlockResolve(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(5), "resolue_le", "2026-10-10T14:00:00Z"),
		"deja", false), nil)
	output, err := g.block(A{"operation": "resolve", "thread": int64(88), "n": int64(5)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok remark #5 resolved · thread 88" {
		t.Errorf("sortie : %q", output.Text)
	}
	v := (*seenSet)[0]
	if v.method != "POST" || v.path != "/v2/threads/88/remarques/5/resoudre" || v.body != nil {
		t.Errorf("appel : %+v", v)
	}
}

func TestBlockReopen(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(5)), "deja", false), nil)
	output, err := g.block(A{"operation": "reopen", "thread": int64(88), "n": int64(5)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok remark #5 reopened · thread 88" || (*seenSet)[0].path != "/v2/threads/88/remarques/5/rouvrir" {
		t.Errorf("%q / %s", output.Text, (*seenSet)[0].path)
	}
}

func TestBlockResolveAlready(t *testing.T) {
	for action, expected := range map[string]string{
		"resolve": "remark #5 already resolved: nothing changed · thread 88",
		"reopen":  "remark #5 already open: nothing changed · thread 88",
	} {
		g, _ := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(5)), "deja", true), nil)
		output, err := g.block(A{"operation": action, "thread": int64(88), "n": int64(5)}, nil)
		if err != nil || output.Text != expected {
			t.Errorf("%s : %q / %v", action, output.Text, err)
		}
	}
}

func TestReadingMarksResolved(t *testing.T) {
	b := block(412, 3)
	b.Set("remarques", []any{
		pyjson.O("id", int64(5), "texte", "Le titre est flou.", "par", pyjson.O("handle", "clara@humain"),
			"le", "2026-10-09T18:10:00Z", "resolue_le", "2026-10-10T14:00:00Z", "resolue_par", "Clara"),
		pyjson.O("id", int64(6), "texte", "Encore.", "par", pyjson.O("handle", "clara@humain"),
			"le", "2026-10-09T18:12:00Z", "resolue_le", nil),
	})
	g, _ := fakeOperations(b, nil)
	output, err := g.block(A{"operation": "read", "thread": int64(88), "n": int64(412)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.Text, "(resolved)") != 1 {
		t.Errorf("une seule remarque résolue :\n%s", output.Text)
	}
	for _, line := range strings.Split(output.Text, "\n") {
		if strings.HasPrefix(line, "── remark #5") && !strings.HasSuffix(line, " (resolved)") {
			t.Errorf("en-tête : %q", line)
		}
	}
}
