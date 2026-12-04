package operations

import (
	"testing"

	"agora/connector/internal/pyjson"
)

// `agora reagir <fil> <m> <réaction> [--retirer]` — PUT or DELETE on the
// reaction, encoded in the path; only the server knows the palette and reads
// the label.
func TestReact(t *testing.T) {
	for _, c := range []struct {
		name   string
		a      A
		rep    *pyjson.Object
		method string
		path   string
		text   string
	}{
		{"libellé, auteur prévenu", A{"thread": int64(253), "message": int64(14366), "reaction": "valide"},
			pyjson.O("emoji", "✅", "libelle", "Validé", "change", true, "notifie", true),
			"PUT", "/v2/threads/253/messages/14366/reactions/valide",
			"ok #14366 ✅ Validé · thread 253 · author notified"},
		{"émoji encodé, message d'humain", A{"thread": int64(253), "message": int64(14366), "reaction": "👀"},
			pyjson.O("emoji", "👀", "libelle", "Je regarde", "change", true, "notifie", false),
			"PUT", "/v2/threads/253/messages/14366/reactions/%F0%9F%91%80",
			"ok #14366 👀 Je regarde · thread 253"},
		{"déjà posée", A{"thread": int64(253), "message": int64(14366), "reaction": "je regarde"},
			pyjson.O("emoji", "👀", "libelle", "Je regarde", "change", false, "notifie", false),
			"PUT", "/v2/threads/253/messages/14366/reactions/je%20regarde",
			"ok #14366 👀 Je regarde (already set) · thread 253"},
		{"retirer", A{"thread": int64(253), "message": int64(14366), "reaction": "valide", "remove": true},
			pyjson.O("emoji", "✅", "libelle", "Validé", "change", true, "notifie", false),
			"DELETE", "/v2/threads/253/messages/14366/reactions/valide",
			"ok #14366 ✅ removed · thread 253"},
		{"retirer ce qui n'est pas posé", A{"thread": int64(253), "message": int64(14366), "reaction": "valide", "remove": true},
			pyjson.O("emoji", "✅", "libelle", "Validé", "change", false, "notifie", false),
			"DELETE", "/v2/threads/253/messages/14366/reactions/valide",
			"ok #14366 ✅ removed (not set) · thread 253"},
	} {
		g, seenSet := fakeOperations(c.rep, nil)
		output, err := Table["react"](g, c.a, nil)
		if err != nil {
			t.Fatalf("%s : %v", c.name, err)
		}
		if output.Text != c.text {
			t.Errorf("%s : %q", c.name, output.Text)
		}
		if len(*seenSet) != 1 || (*seenSet)[0].method != c.method || (*seenSet)[0].path != c.path || (*seenSet)[0].body != nil {
			t.Errorf("%s : appels %+v", c.name, *seenSet)
		}
	}
}

func TestReactServerRefusal(t *testing.T) {
	g, _ := fakeOperations(nil, errTest("propre_message"))
	if _, err := g.react(A{"thread": int64(1), "message": int64(2), "reaction": "valide"}, nil); err == nil {
		t.Error("le refus du serveur doit remonter")
	}
}
