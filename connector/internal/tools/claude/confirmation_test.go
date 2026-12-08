package claude

// agora#23: the false wake-up failures of push sessions. A delivery whose proof
// lands late, or in another transcript of the same conversation, is confirmed
// by the bounded recheck; a deposit whose socket vanished with the session is
// "session ended", not a delivery failure.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// shortConfirmation: the confirmation windows of a test, restored after it.
func shortConfirmation(t *testing.T, first, recheck time.Duration) {
	t.Helper()
	step, timeout, rstep, r := confirmationStep, confirmationTimeout, confirmationRecheckStep, confirmationRecheck
	confirmationStep, confirmationTimeout = 5*time.Millisecond, first
	confirmationRecheckStep, confirmationRecheck = 10*time.Millisecond, recheck
	t.Cleanup(func() {
		confirmationStep, confirmationTimeout, confirmationRecheckStep, confirmationRecheck = step, timeout, rstep, r
	})
}

// transcriptIn: a transcript of conversation `key` under project folder `project`.
func transcriptIn(t *testing.T, b *bench, project, key, content string) string {
	t.Helper()
	d := filepath.Join(b.c.root, "projects", project)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, key+".jsonl")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The proof appears after the first window, in a transcript of the same
// conversation that did not exist at the write: confirmed, not a failure.
func TestDeliveryConfirmedOnRecheck(t *testing.T) {
	shortConfirmation(t, 30*time.Millisecond, 3*time.Second)
	b := newBench(t)
	first := transcriptIn(t, b, "-a", "cse_late", "{\"type\":\"permission-mode\"}\n")
	l := b.delivery("cse_late", "")
	marker := "a plain ascii message from agora"
	before := transcriptSizes(b.c.transcriptPaths("cse_late"))
	go func() {
		time.Sleep(100 * time.Millisecond) // past the first window
		d := filepath.Join(b.c.root, "projects", "-b")
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "cse_late.jsonl"),
			[]byte("{\"type\":\"queue-operation\",\"content\":\""+marker+"\"}\n"), 0o600)
	}()
	if err := l.waitProof(before, marker); err != nil {
		t.Fatalf("late proof in another transcript: %v", err)
	}
	if _, ok := before[first]; !ok || len(before) != 1 {
		t.Errorf("sizes before the write: %v", before)
	}
}

// Nothing ever shows: unconfirmed once the bounded recheck is over, not before.
func TestDeliveryUnconfirmedAfterBoundedRecheck(t *testing.T) {
	shortConfirmation(t, 20*time.Millisecond, 100*time.Millisecond)
	b := newBench(t)
	transcriptIn(t, b, "-a", "cse_held", "{\"type\":\"permission-mode\"}\n")
	l := b.delivery("cse_held", "")
	start := time.Now()
	err := l.waitProof(transcriptSizes(b.c.transcriptPaths("cse_held")), "a plain ascii message from agora")
	var ec *confirmationError
	if !errors.As(err, &ec) {
		t.Fatalf("held message: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 120*time.Millisecond || elapsed > 2*time.Second {
		t.Errorf("unconfirmed after %s: want the first window plus the bounded recheck", elapsed)
	}
}

// The socket vanished with the session (outside the wake-up table): the
// deposit is "session ended", not a delivery failure.
func TestDepositAfterSocketGoneIsSessionEnded(t *testing.T) {
	b := newBench(t)
	l := b.delivery("cse_gone", filepath.Join(t.TempDir(), "gone.sock"))
	l.mode = "bypass"
	err := l.Deliver("a plain ascii message from agora", map[string]any{"id": 7})
	if !errors.Is(err, contract.SessionEndedRefusal) {
		t.Fatalf("socket gone: %v (%T), want a session-ended refusal", err, err)
	}
	if !strings.Contains(err.Error(), "session ended") {
		t.Errorf("reason: %q", err)
	}
}
