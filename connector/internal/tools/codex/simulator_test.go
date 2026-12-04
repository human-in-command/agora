package codex

// The Codex daemon simulator: a fake WebSocket server on a Unix socket, which
// answers like the recorded 0.167.2 daemon (testdata/: the real error of the
// probe, the scenario recorded on a real daemon with a local fake model, the real
// hook inputs; hook-perm.json follows the hooks documentation, for lack of a
// command subject to approval on the bench). No network, no binary.

import (
	"encoding/json"
	"os"
	"testing"
)

// realProbe: the error the real daemon returns to an unknown method.
func realProbe(t *testing.T) *RPCError {
	t.Helper()
	b, err := os.ReadFile("testdata/sonde-0.167.2.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Message
	if err := json.Unmarshal(b, &m); err != nil || m.Error == nil {
		t.Fatalf("sonde illisible : %v", err)
	}
	return m.Error
}

// shortFolder: a temporary directory with a short path (a Unix socket fits in
// 108 bytes).
func shortFolder(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "cx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}
