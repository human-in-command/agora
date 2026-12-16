//go:build !windows

package opencode

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A process that writes when told to stop does not erase the reason of the stop:
// the turn stays a failure, so its messages are not acknowledged.
func TestSilentTurnSurvivesLateOutput(t *testing.T) {
	dir := t.TempDir()
	out, ready := filepath.Join(dir, "turn.out"), filepath.Join(dir, "ready")
	script := `trap 'echo "{\"type\":\"step_finish\",\"part\":{}}"; exit 0' TERM
: > "$0"
while :; do sleep 0.1; done`
	if err := syscall.Mkfifo(ready, 0o600); err != nil {
		t.Fatal(err)
	}
	turn, err := startTurnOnFiles([]string{"/bin/sh", "-c", script, ready}, dir, os.Environ(), out, filepath.Join(dir, "turn.err"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = turn.Stop() })
	// Blocks until the fake turn, its trap set, opens the pipe.
	if _, err := os.ReadFile(ready); err != nil {
		t.Fatal(err)
	}
	(&Agent{}).stopTurn(&conversation{}, &persistedTurn{Output: out}, turn, silentTurnMessage)
	output, _ := turn.Result()
	r := ParseOutput(output)
	if r.Steps != 1 || r.Err() == nil || !r.RateLimited() {
		t.Fatalf("late output: want a rate limited failure after one late step, got %+v from %q", r, output)
	}
}
