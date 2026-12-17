package turnspine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The verdict on a turn is computed here, once, for every tool — these
// tests pin the rule: errProcessExited alone is no error (the output
// decides), a real exit code counts only when the output did not decide,
// and an output cut before the turn's last event is not a finished turn.

func TestClassifyDone(t *testing.T) {
	t.Parallel()
	done, cause := Classify(Facts{Tool: "pi", Settled: true, Outcome: "ok", Requests: 1, Text: "hi"}, nil)
	if !done || cause != "" {
		t.Fatalf("a finished turn with a reply is done: %v %q", done, cause)
	}
}

func TestClassifyReadoptedExitIsNoError(t *testing.T) {
	t.Parallel()
	// a re-adopted turn always carries errProcessExited: alone, no error
	done, cause := Classify(Facts{Tool: "pi", Settled: true, Outcome: "ok", Requests: 1}, ErrProcessExited)
	if !done || cause != "" {
		t.Fatalf("errProcessExited alone is no error: %v %q", done, cause)
	}
}

func TestClassifyRealExitErrorWhenOutputDidNotDecide(t *testing.T) {
	t.Parallel()
	exit := fmt.Errorf("exit status 2")
	done, cause := Classify(Facts{Tool: "dsh", Settled: true}, exit)
	if done || cause == "" {
		t.Fatalf("a real exit code counts when the output did not decide: %v %q", done, cause)
	}
	if !strings.Contains(cause, "dsh:") || !strings.Contains(cause, "exit status 2") {
		t.Fatalf("cause: %q", cause)
	}
	// ...but not when the output decided
	done, _ = Classify(Facts{Tool: "dsh", Settled: true, Outcome: "ok", Requests: 1}, exit)
	if !done {
		t.Fatal("an outcome in the output wins over the exit code")
	}
}

func TestClassifyCutOutputIsNotFinished(t *testing.T) {
	t.Parallel()
	// the output stops before the turn's last event: not finished, whatever
	// the exit code (a re-adopted turn included)
	for _, exit := range []error{nil, ErrProcessExited, fmt.Errorf("exit status 1")} {
		done, cause := Classify(Facts{Tool: "pi", Settled: false, Outcome: "ok", Requests: 1}, exit)
		if done || !strings.Contains(cause, "not finished") {
			t.Fatalf("exit %v: cut output is not finished: %v %q", exit, done, cause)
		}
	}
	// an error/aborted outcome in the output wins over the cut
	done, cause := Classify(Facts{Tool: "pi", Settled: false, Outcome: "error", ErrMessage: "429: x", ErrStatus: 429}, ErrProcessExited)
	if done || !strings.Contains(cause, "429") {
		t.Fatalf("an error outcome is the verdict: %v %q", done, cause)
	}
}

func TestClassifyFailed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		f    Facts
		want string
	}{
		{"error with message", Facts{Tool: "pi", Settled: true, Outcome: "error", ErrMessage: "boom", Requests: 1}, "pi: boom"},
		{"error without message", Facts{Tool: "pi", Settled: true, Outcome: "error"}, "pi: turn ended on an error"},
		{"aborted outcome", Facts{Tool: "dsh", Settled: true, Outcome: "aborted"}, "dsh: turn aborted"},
		{"aborted flag", Facts{Tool: "dsh", Settled: true, Outcome: "ok", Aborted: true, Requests: 1}, "dsh: turn aborted"},
		{"no reply", Facts{Tool: "pi", Settled: true, Outcome: "ok"}, "pi: no assistant reply in the event stream"},
	}
	for _, c := range cases {
		done, cause := Classify(c.f, nil)
		if done || cause != c.want {
			t.Errorf("%s: done=%v cause=%q, want %q", c.name, done, cause, c.want)
		}
	}
}

func TestRateLimited(t *testing.T) {
	t.Parallel()
	if !RateLimited("error", 429) {
		t.Fatal("structured 429 on an error outcome is a quota refusal")
	}
	if RateLimited("error", 500) || RateLimited("ok", 429) || RateLimited("error", 0) {
		t.Fatal("only outcome=error with the structured 429 decides")
	}
}

func TestQuotaWindow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if w, r, ok := QuotaWindow(false, "429", now); ok || w != "" || !r.IsZero() {
		t.Fatalf("not rate-limited: no window: %q %v %v", w, r, ok)
	}
	if w, r, ok := QuotaWindow(true, "daily quota exceeded", now); !ok || w != "jour" || r.Hour() != 0 || r.Day() != 3 {
		t.Fatalf("daily: %q %v %v", w, r, ok)
	}
	if w, _, ok := QuotaWindow(true, "monthly budget credit exhausted", now); !ok || w != "cycle" {
		t.Fatalf("cycle: %q %v", w, ok)
	}
	if w, r, ok := QuotaWindow(true, "429 temporarily rate-limited", now); !ok || w != "5h" || !r.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("transient: %q %v %v", w, r, ok)
	}
}

func TestFirstFile(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	f := filepath.Join(d, "bin")
	if err := os.WriteFile(f, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FirstFile([]string{"", filepath.Join(d, "missing"), d, f}); got != f {
		t.Fatalf("FirstFile: %q", got)
	}
	if got := FirstFile([]string{"", filepath.Join(d, "missing")}); got != "" {
		t.Fatalf("no candidate: %q", got)
	}
}

func TestClassifyExitErrorCarriesStderr(t *testing.T) {
	t.Parallel()
	_, cause := Classify(Facts{Tool: "pi", Stderr: "line one\nline two"}, fmt.Errorf("exit status 3"))
	if !strings.Contains(cause, "stderr:") || !strings.Contains(cause, "line one") {
		t.Fatalf("the stderr tail is in the cause: %q", cause)
	}
	if errors.Is(nil, ErrProcessExited) {
		t.Fatal("sanity")
	}
}
