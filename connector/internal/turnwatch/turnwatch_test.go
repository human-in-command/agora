package turnwatch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWatchReadsOnlyWholeNewLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turn.err")
	var seen []string
	w := Watch{Path: path, Match: func(l string) (string, bool) {
		seen = append(seen, l)
		return l, l == "stop"
	}}
	for _, step := range []struct {
		written string
		stop    bool
	}{{"one\nst", false}, {"one\nst", false}, {"one\nstop\n", true}} {
		if err := os.WriteFile(path, []byte(step.written), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, stop := w.Next(); stop != step.stop {
			t.Fatalf("after %q: stop = %v", step.written, stop)
		}
	}
	if len(seen) != 2 || seen[0] != "one" || seen[1] != "stop" {
		t.Fatalf("lines seen: %q", seen)
	}
}
