package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// `agora bloc remarque --repond <n>` sends `repond`; the output says the
// answer on the passage, or that the target had none, and the server's
// reminder; reading says "sur le même passage que #n".

func TestBlockRemarkReplies(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(9)), "bloc_id", int64(412),
		"reveille", nil, "repond_a", int64(7), "ancre_reprise", true, "rappel", nil), nil)
	output, err := g.block(A{"operation": "remark", "thread": int64(98), "n": int64(412),
		"reply_to": int64(7)}, txt("Allongé à cinq jours."))
	if err != nil || output.Text != "ok remark #9 on block #412 (reply to #7, on its passage) · thread 98" {
		t.Fatalf("%q / %v", output.Text, err)
	}
	if c := jsonBody((*seenSet)[0].body); c != `{"texte": "Allongé à cinq jours.", "repond": 7}` {
		t.Errorf("corps : %s", c)
	}
}

func TestBlockRemarkReplyWithoutAnchorAndReminder(t *testing.T) {
	g, _ := fakeOperations(pyjson.O("remarque", pyjson.O("id", int64(9)), "bloc_id", int64(412),
		"reveille", nil, "repond_a", int64(8), "ancre_reprise", false,
		"rappel", pyjson.O("texte", "l'humain attend une réponse sur son passage : #7")), nil)
	output, err := g.block(A{"operation": "remark", "thread": int64(98), "n": int64(412),
		"reply_to": int64(8)}, txt("Vu."))
	if err != nil {
		t.Fatal(err)
	}
	expected := "ok remark #9 on block #412 · thread 98\n#8 does not quote a passage: reply without anchor\n" +
		"reminder: l'humain attend une réponse sur son passage : #7"
	if output.Text != expected {
		t.Errorf("%q", output.Text)
	}
}

func TestBlockReadSamePassage(t *testing.T) {
	b := block(412, 4)
	response := anchoredRemark("intact")
	response.Set("id", int64(9))
	response.Set("texte", "Allongé.")
	b.Set("remarques", []any{anchoredRemark("intact"), response})
	g, _ := fakeOperations(b, nil)
	output, err := g.block(A{"operation": "read", "thread": int64(98), "n": int64(412)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Text, "on \"le délai de trois jours\"\nTrop court.") ||
		!strings.Contains(output.Text, "on \"le délai de trois jours\" · on the same passage as #7\nAllongé.") {
		t.Errorf("%s", output.Text)
	}
}
