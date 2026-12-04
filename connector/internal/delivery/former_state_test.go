package delivery

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// A line of etat/livraisons.json written with the former keys is read as one of
// now, and written back in English.
func TestFormerDeliveryLine(t *testing.T) {
	sig, err := ReadSignal(map[string]any{"outil": "claude-code", "session_id": int64(61), "cle": "k1", "pid": 42,
		"jeton": "t", "nom": "n", "depot": "r", "cwd": "/d", "acces": "commande", "boite": true, "signe_le": 12.5})
	if err != nil {
		t.Fatal(err)
	}
	if sig.Tool != "claude-code" || sig.Key != "k1" || sig.Token != "t" || sig.Name != "n" || sig.Repository != "r" ||
		sig.Access != "commande" || !sig.Inbox || sig.SignalledAt != 12.5 {
		t.Fatalf("%+v", sig)
	}
	line := pyjson.Dumps(stateLine(sig, true), -1)
	want := `{"tool": "claude-code", "session_id": 61, "key": "k1", "pid": 42, "token": "t", "name": "n", ` +
		`"repository": "r", "cwd": "/d", "access": "command", "mailbox": true, "signalled_at": 12.5}`
	if line != want {
		t.Errorf("%s", line)
	}
	again, err := ReadSignal(stateLine(sig, false))
	if err != nil || again.Access != "commande" || again.Token != "" || strings.Contains(line, "jeton") {
		t.Errorf("%+v %v", again, err)
	}
}
