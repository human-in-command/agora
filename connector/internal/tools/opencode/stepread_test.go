package opencode

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The server is read once per new step of the run — not while a tool runs, not at a fixed rhythm.
func TestServerIsReadOncePerNewStep(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "t.out")
	write := func(s string) {
		f, err := os.OpenFile(out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(s)
		_ = f.Close()
	}
	reads := 0
	fetch := func() ([]sessionMessage, error) { reads++; return nil, nil }
	r := &stepRead{}
	write(`{"type":"step_start","sessionID":"ses_x"}` + "\n")
	r.read(out, fetch)
	r.read(out, fetch) // same step, a tool running: the cache answers
	write(`{"type":"tool_use","part":{"state":{"output":"..."}}}` + "\n")
	r.read(out, fetch)
	if reads != 1 {
		t.Fatalf("one reading for one step, got %d", reads)
	}
	write(`{"type":"step_finish"}` + "\n" + `{"type":"step_start"}` + "\n")
	r.read(out, fetch)
	r.read(out, fetch)
	if reads != 2 {
		t.Fatalf("one more reading for the new step, got %d", reads)
	}
	// A half-written line is not counted before it is whole.
	write(`{"type":"step_st`)
	r.read(out, fetch)
	if reads != 2 {
		t.Fatalf("a partial line is no step, got %d", reads)
	}
	write(`art"}` + "\n")
	r.read(out, fetch)
	if reads != 3 {
		t.Fatalf("the completed line is a step, got %d", reads)
	}
	// A failed reading is retried at the next call, not cached.
	write(`{"type":"step_start"}` + "\n")
	failing := func() ([]sessionMessage, error) { reads++; return nil, errors.New("down") }
	if _, ok := r.read(out, failing); ok {
		t.Fatal("a failed reading is reported")
	}
	r.read(out, fetch)
	if reads != 5 {
		t.Fatalf("got %d", reads)
	}
}
