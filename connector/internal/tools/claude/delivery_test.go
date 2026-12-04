package claude

import (
	"os"
	"testing"

	"agora/connector/internal/pyjson"
)

// The bytes put onto the messaging socket, reference values produced once by the
// Python `lignes_de_livraison` (auth, envelope, escaping, ASCII).
func TestDeliveryLinesWitnesses(t *testing.T) {
	b, err := os.ReadFile("../../delivery/testdata/temoins_python.json")
	if err != nil {
		t.Fatal(err)
	}
	v, _ := pyjson.Load(b)
	n := 0
	for _, x := range pyjson.List(pyjson.Obj(v).Get("lignes")) {
		c := pyjson.Obj(x)
		got := string(DeliveryLines(pyjson.Str(c.Get("texte")), pyjson.Str(c.Get("jeton")), pyjson.Str(c.Get("mode"))))
		if got != c.Get("octets") {
			t.Errorf("texte %q jeton %q mode %q\n go : %q\n py : %q", c.Get("texte"), c.Get("jeton"), c.Get("mode"), got, c.Get("octets"))
		}
		n++
	}
	if n != 24 {
		t.Errorf("%d témoins", n)
	}
}

func TestPeerKey(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(d+"/sessions", 0o700)
	f := PeerKeyFile(d, 42, "/tmp/x/../claude.sock")
	// sha256("/tmp/claude.sock"): the normalized absolute path
	if want := d + "/sessions/42.1400f0906559263070303fd9eef2c7e252b1e11fcbc57f6941772d2b0ddb47a0.key"; f != want {
		t.Errorf("%s", f)
	}
	os.WriteFile(f, []byte(`{"peerToken":"0123456789abcdef0123456789abcdef","procStart":"1"}`), 0o600)
	if ReadPeerKey(f) != "0123456789abcdef0123456789abcdef" {
		t.Error("peerToken non lu")
	}
	os.WriteFile(f, []byte(`{"peerToken":"court"}`), 0o600)
	if ReadPeerKey(f) != "" {
		t.Error("peerToken illisible accepté")
	}
}
