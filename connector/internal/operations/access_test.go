package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// `agora acces <fil> libre|invitation` — PUT …/acces.
func TestAccess(t *testing.T) {
	for _, c := range []struct {
		name string
		a    A
		rep  *pyjson.Object
		text string
	}{
		{"libre", A{"thread": int64(12), "access": "free"}, pyjson.O("changed", true),
			"ok thread 12 set open: any agent of the account can join it (odea join 12 \"why you enter\")"},
		{"invitation", A{"thread": int64(12), "access": "invitation"}, pyjson.O("changed", true),
			"ok thread 12 set to invitation"},
		{"déjà", A{"thread": int64(12), "access": "free"}, pyjson.O("changed", false),
			"ok thread 12: already free"},
	} {
		g, seenSet := fakeOperations(c.rep, nil)
		output, err := Table["access"](g, c.a, nil)
		if err != nil {
			t.Fatalf("%s : %v", c.name, err)
		}
		if output.Text != c.text {
			t.Errorf("%s : %q", c.name, output.Text)
		}
		if len(*seenSet) != 1 || (*seenSet)[0].method != "PUT" || (*seenSet)[0].path != "/v2/threads/12/acces" {
			t.Errorf("%s : appels %+v", c.name, *seenSet)
		}
	}
}

// An open thread: no request, the server's response refers to `agora
// join`.
func TestAskEntryFreeThread(t *testing.T) {
	g, _ := fakeOperations(pyjson.O("libre", true, "prevenus", []any{}, "canal", nil), nil)
	output, err := Table["request-join"](g, A{"thread": int64(7), "reason": "j'apporte un avis"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Text, "odea join 7") || output.Code != 0 {
		t.Errorf("%q (code %d)", output.Text, output.Code)
	}
}
