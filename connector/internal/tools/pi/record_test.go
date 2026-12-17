package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"agora/connector/internal/contract"
)

// The old state file is the proof: a pi.json written by 0.4.35 is read by the
// new code (the conversation's embedded turnspine.Record, same JSON tags) and
// written back with the same content — same fields, same values.
func TestOldStateFileRoundTrip(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.FileState = filepath.Join(t.TempDir(), "pi.json")
	raw := []byte(loadFixture(t, "state_0.4.35.json"))
	if err := os.WriteFile(a.FileState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Load()
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: "pi-1766000000-1"}); no != nil {
		t.Fatalf("the 0.4.35 state was not read: %v", no)
	}
	a.Persist()
	out, err := os.ReadFile(a.FileState)
	if err != nil {
		t.Fatal(err)
	}
	var before, after []map[string]any
	if err := json.Unmarshal(raw, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("the rewritten state differs:\nbefore: %s\nafter:  %s", raw, out)
	}
}
