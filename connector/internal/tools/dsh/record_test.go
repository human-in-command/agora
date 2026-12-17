package dsh

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"agora/connector/internal/contract"
)

// The old state file is the proof: a dsh.json written by 0.4.35 is read by
// the new code (the conversation's embedded turnspine.Record, same JSON
// tags) and written back with the same content — same fields, same values.
func TestOldStateFileRoundTrip(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.FileState = filepath.Join(t.TempDir(), "dsh.json")
	raw := []byte(loadFixture(t, "state_0.4.35.json"))
	if err := os.WriteFile(a.FileState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Load()
	key := "dsh-1766000000-1"
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: key}); no != nil {
		t.Fatalf("the 0.4.35 state was not read: %v", no)
	}
	a.Mu.Lock()
	c := a.Convs[key]
	a.Mu.Unlock()
	if c == nil || c.SessionID != "session-11111111-2222-4333-8444-555555555555" || c.LastPhase != "turn_end" {
		t.Fatalf("the dsh-only fields were not read: %+v", c)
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
