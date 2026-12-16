//go:build !windows

package opencode

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A process that writes when told to stop does not erase the reason of the stop:
// the turn stays a failure, so its messages are not acknowledged.
func TestSilentTurnSurvivesLateOutput(t *testing.T) {
	dir := t.TempDir()
	out, ready := filepath.Join(dir, "turn.out"), filepath.Join(dir, "ready")
	script := `trap 'echo "{\"type\":\"step_finish\",\"part\":{}}"; exit 0' TERM
: > "$0"
while :; do sleep 0.1; done`
	turn, err := startTurnOnFiles([]string{"/bin/sh", "-c", script, ready}, dir, os.Environ(), out, filepath.Join(dir, "turn.err"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = turn.Stop() })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake turn did not start")
		}
	}
	(&Agent{}).stopSilentTurn(&conversation{}, &persistedTurn{Output: out}, turn)
	output, _ := turn.Result()
	r := ParseOutput(output)
	if r.Steps != 1 || r.Err() == nil || !r.RateLimited() {
		t.Fatalf("late output: want a rate limited failure after one late step, got %+v from %q", r, output)
	}
}
