package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// `agora passerelle <fil>` — list, create, revoke, redo.
func TestGateway(t *testing.T) {
	alive := pyjson.O("id", int64(3), "nom", "Jean", "etat", "a_activer",
		"expire_le", "2026-11-21T10:00:00Z", "code", "agp-abc", "lien", "https://x/passerelle#agp-abc",
		"doc", "# Passerelle Agora")
	for _, c := range []struct {
		name, method, path string
		a                  A
		rep                *pyjson.Object
		contains           []string
	}{
		{"lister", "GET", "/v2/threads/12/passerelles", A{"thread": int64(12)},
			pyjson.O("passerelles", []any{alive}),
			[]string{"#3 Jean (guest) · code to share · until 2026-11-21 10:00 UTC", "code: agp-abc", "--doc"}},
		{"vide", "GET", "/v2/threads/12/passerelles", A{"thread": int64(12)},
			pyjson.O("passerelles", []any{}), []string{"no gateway", "--create"}},
		{"doc", "GET", "/v2/threads/12/passerelles", A{"thread": int64(12), "doc": int64(3)},
			pyjson.O("passerelles", []any{alive}), []string{"# Passerelle Agora"}},
		{"creer-292", "POST", "/v2/threads/12/passerelles", A{"thread": int64(12), "create": "Jean"},
			pyjson.O("id", int64(3), "nom", "Jean", "etat", "a_activer", "expire_le", "2026-11-21T10:00:00Z",
				"code", "agp-abc", "lien", "https://x/passerelle#agp-abc", "doc", "# Passerelle Agora",
				"a_envoyer", "Code : agp-abc\nhttps://x/passerelle/doc"),
			[]string{"to send", "https://x/passerelle/doc", "--doc 3"}},
		{"creer", "POST", "/v2/threads/12/passerelles", A{"thread": int64(12), "create": "Jean", "duration": int64(4)},
			alive, []string{"ok gateway created", "link: https://x/passerelle#agp-abc", "# Passerelle Agora"}},
		{"revoquer", "POST", "/v2/threads/12/passerelles/3/revoquer", A{"thread": int64(12), "revoke": int64(3)},
			pyjson.O("id", int64(3), "nom", "Jean", "etat", "revoquee", "expire_le", "2026-11-21T10:00:00Z"),
			[]string{"ok revoked", "revoked"}},
		{"rearmer", "POST", "/v2/threads/12/passerelles/3/rearmer", A{"thread": int64(12), "rearm": int64(3)},
			alive, []string{"ok new code", "agp-abc"}},
	} {
		g, seenSet := fakeOperations(c.rep, nil)
		output, err := Table["gateway"](g, c.a, nil)
		if err != nil {
			t.Fatalf("%s : %v", c.name, err)
		}
		for _, x := range c.contains {
			if !strings.Contains(output.Text, x) {
				t.Errorf("%s : %q sans %q", c.name, output.Text, x)
			}
		}
		if len(*seenSet) != 1 || (*seenSet)[0].method != c.method || (*seenSet)[0].path != c.path {
			t.Errorf("%s : appels %+v", c.name, *seenSet)
		}
	}
}
