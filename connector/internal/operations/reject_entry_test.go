package operations

import (
	"testing"

	"agora/connector/internal/pyjson"
)

func TestRejectEntry(t *testing.T) {
	rep := pyjson.O(
		"thread_id", int64(2548),
		"demande_id", int64(12),
		"retirees", int64(1),
		"prevenu", "assistant-gemini@sentinel#assist",
		"motif", "Fil perso de Clara",
	)
	g, seenSet := fakeOperations(rep, nil)
	out, err := Table["reject-join"](g, A{
		"thread": int64(2548),
		"target": "assistant-gemini@sentinel",
		"reason": "Fil perso de Clara",
	}, nil)
	if err != nil {
		t.Fatalf("erreur inattendue : %v", err)
	}
	if len(*seenSet) != 1 || (*seenSet)[0].method != "POST" || (*seenSet)[0].path != "/v2/threads/2548/refuser-entree" {
		t.Fatalf("appels = %+v", *seenSet)
	}
	expected := "ok entry request rejected · thread 2548 · assistant-gemini@sentinel#assist notified"
	if out.Text != expected {
		t.Fatalf("sortie = %q, attendu %q", out.Text, expected)
	}
}
