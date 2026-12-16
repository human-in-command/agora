package turnwatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchReadsOnlyWholeNewLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turn.err")
	var seen []string
	w := Watch{Path: path, Match: func(l string) (string, Verdict) {
		seen = append(seen, l)
		if l == "stop" {
			return l, Stop
		}
		return l, Ignore
	}}
	for _, step := range []struct {
		written string
		stop    bool
	}{{"one\nst", false}, {"one\nst", false}, {"one\nstop\n", true}} {
		if err := os.WriteFile(path, []byte(step.written), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, stop := w.Next(0, time.Now()); stop != step.stop {
			t.Fatalf("after %q: stop = %v", step.written, stop)
		}
	}
	if len(seen) != 2 || seen[0] != "one" || seen[1] != "stop" {
		t.Fatalf("lines seen: %q", seen)
	}
}

func TestWatchGivesUpOnLastingRefusals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turn.err")
	w := Watch{Path: path, Match: func(l string) (string, Verdict) { return l, Refused }}
	var log []byte
	start := time.Unix(1_000_000, 0)
	for _, step := range []struct {
		after   time.Duration
		written int64
		stop    bool
	}{
		{0, 0, false},
		{Patience - time.Second, 0, false},
		// The turn wrote: the series starts again.
		{Patience, 10, false},
		{Patience + time.Second, 10, false},
		{2*Patience + time.Second, 10, true},
	} {
		log = append(log, "refused\n"...)
		if err := os.WriteFile(path, log, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, stop := w.Next(step.written, start.Add(step.after)); stop != step.stop {
			t.Fatalf("after %s, %d written: stop = %v", step.after, step.written, stop)
		}
	}
}
