package vibe

import (
	"os"
	"path/filepath"
	"testing"
)

// The state on disk does not change with the shared spine: a vibe.json
// written by an older connector — same file name, same JSON fields — is read
// back by the new code, and a persisted turn in it is re-adopted, not lost.
// The fixture is sanitized: no path, name or key of any real machine.
func TestOldStateFileWithPersistedTurn(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	a := &Agent{
		convs:     map[string]*conversation{},
		byJob:     map[string]*conversation{},
		fileState: filepath.Join(d, "vibe.json"),
	}
	raw, err := os.ReadFile("testdata/state_vibe_old.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.fileState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	a.load()
	c := a.convs["vibe-1766000000-1"]
	if c == nil {
		t.Fatal("the conversation of the old state file was not loaded")
	}
	if c.Conversation != "11111111-1111-4111-8111-111111111111" || c.SID != 42 {
		t.Fatalf("fields: %+v", c)
	}
	ev := c.Persisted
	if ev == nil {
		t.Fatal("the persisted turn was not read")
	}
	if ev.PID != 12345 || ev.Start != "424242" ||
		ev.Output != "/state/vibe-tours/odea-vibe-vibe-1766000000-1-1766000000000000001.out" ||
		ev.Errors != "/state/vibe-tours/odea-vibe-vibe-1766000000-1-1766000000000000001.err" ||
		ev.OutputDir != "/state/vibe-tours/odea-vibe-vibe-1766000000-1-1766000000000000001.dir" ||
		ev.StartedAt != "2026-01-02T03:04:05.000000000Z" || !ev.Detached || !ev.First ||
		len(ev.Messages) != 1 || ev.Messages[0] != "191977" {
		t.Fatalf("persisted turn: %+v", ev)
	}
	// the re-adoption classification reads it: alive with the same start time
	if got := turnTail(ev.PID, ev.Start, "424242", true); got != followTurn {
		t.Fatalf("tail: %v", got)
	}
	if got := turnTail(ev.PID, ev.Start, "other", true); got != readTurn {
		t.Fatalf("tail with another start: %v", got)
	}
	// the terminated conversation is loaded too, and stays terminated
	c2 := a.convs["vibe-1766000000-2"]
	if c2 == nil || !c2.Terminated || c2.Persisted != nil {
		t.Fatalf("second conversation: %+v", c2)
	}
}
