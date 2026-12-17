package vibe

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// Across a connector restart, the persisted acknowledgements of a vibe.json
// (`to_acknowledge`) are resumed by the reopened delivery: the message is
// reported entered (not lost) and a re-delivered same id queues nothing (not
// delivered twice).
func TestDeliveryAcksAcrossRestart(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	a := &Agent{
		convs:     map[string]*conversation{},
		byJob:     map[string]*conversation{},
		fileState: filepath.Join(d, "vibe.json"),
	}
	old := `[{"key":"vibe-1766000000-1","job":"vibe-1766000000-1","folder":"/repo","to_acknowledge":["191977"]}]`
	if err := os.WriteFile(a.fileState, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	a.load()
	del, err := a.OpenDelivery(&contract.LocalSession{Tool: "vibe", Key: "vibe-1766000000-1"}, contract.Signal{})
	if err != nil {
		t.Fatal(err)
	}
	q := a.deliveries.ByKey("vibe-1766000000-1").(*turnspine.Queue[*conversation])
	// not twice: re-delivering the acknowledged id queues nothing
	if err := del.Deliver("again", map[string]any{"id": "191977", "fil": "4941"}); err != nil {
		t.Fatal(err)
	}
	if q.Pending() != 0 {
		t.Fatalf("delivered twice: %d message(s) queued", q.Pending())
	}
	// not lost: the reopened queue reports the persisted ack as entered
	if got := del.(interface{ Entered() []string }).Entered(); len(got) != 1 || got[0] != "191977" {
		t.Fatalf("the ack was lost across the restart: %v", got)
	}
}
