package dsh

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// seedPersistedTurn: a persisted (re-adopted) later turn whose output file
// holds `fixture`, PID dead on the fake machine.
func seedPersistedTurn(t *testing.T, a *Agent, c *conversation, fixture string, messages []string) *persistedTurn {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "turn.out")
	if err := os.WriteFile(out, []byte(loadFixture(t, fixture)), 0o600); err != nil {
		t.Fatal(err)
	}
	ev := &persistedTurn{PID: 424242, Start: "1", Output: out, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Messages: messages}
	a.mu.Lock()
	c.Persisted = ev
	a.mu.Unlock()
	return ev
}

// Defect 1, later turn: a turn re-adopted after a connector restart and finished
// well (`final` completed) is DONE — errProcessExited alone is no error — and
// its messages are acknowledged once.
func TestReadoptedLaterTurnCompletedAcksOnce(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-10"
	id := "session-11111111-2222-4333-8444-555555555555"
	repo := filepath.Join(a.home, "repo")
	seedDshSession(t, a, repo, id)
	c := &conversation{Key: key, Job: key, Folder: repo, SessionID: id, firstDone: make(chan struct{})}
	a.retain(c)
	seedPersistedTurn(t, a, c, "turn_resume.jsonl", []string{"m1", "m2"})
	turnspine.ConcludeTurn(a, c) // the real re-adoption path
	if len(results) != 0 {
		t.Fatalf("a re-adopted turn that finished well is done: %+v", results)
	}
	if !a.alreadyAcked(key, "m1") || !a.alreadyAcked(key, "m2") {
		t.Fatal("messages of the finished turn must be acknowledged")
	}
	acks := c.SpineAcks()
	if len(acks) != 2 {
		t.Fatalf("each message acknowledged once: %v", acks)
	}
}

// Defect 1, later turn, reverse case: the output stops before the `final`
// event (killed mid-turn) — whatever the exit code, the turn is NOT finished:
// TurnFailed, the messages are kept for retry (not acknowledged).
func TestReadoptedLaterTurnCutBeforeFinalKeepsMessages(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-11"
	id := "session-11111111-2222-4333-8444-555555555555"
	repo := filepath.Join(a.home, "repo")
	seedDshSession(t, a, repo, id)
	c := &conversation{Key: key, Job: key, Folder: repo, SessionID: id, firstDone: make(chan struct{})}
	a.retain(c)
	seedPersistedTurn(t, a, c, "turn_cut_before_final.jsonl", []string{"m1"})
	turnspine.ConcludeTurn(a, c)
	if len(results) != 1 || results[0].GaveUp {
		t.Fatalf("cut before final: want one TurnFailed (retryable): %+v", results)
	}
	if a.alreadyAcked(key, "m1") {
		t.Fatal("messages of an unfinished turn must NOT be acknowledged")
	}
}

// Defect 1, first turn, re-adopted and completed: no failure is reported and
// the session id is adopted (errProcessExited carries no error).
func TestReadoptedFirstTurnCompleted(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-12"
	id := "session-11111111-2222-4333-8444-555555555555"
	repo := filepath.Join(a.home, "repo")
	seedDshSession(t, a, repo, id)
	c := &conversation{Key: key, Job: key, Folder: repo, firstDone: make(chan struct{})}
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_success.jsonl"), errProcessExited, "", time.Now())
	if len(results) != 0 {
		t.Fatalf("re-adopted first turn completed: no failure: %+v", results)
	}
	if c.SessionID != id {
		t.Fatalf("session id adopted: %q", c.SessionID)
	}
}

// Defect 1, first turn, re-adopted, output cut before `final`: the session line
// is there and the session is on disk → resumable (TurnFailed); nothing on
// disk → given up (TurnGaveUp).
func TestReadoptedFirstTurnCutBeforeFinal(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	repo := filepath.Join(a.home, "repo")
	id := "session-11111111-2222-4333-8444-555555555555"
	seedDshSession(t, a, repo, id)
	c := &conversation{Key: "dsh-1766000000-13", Job: "dsh-1766000000-13", Folder: repo, firstDone: make(chan struct{})}
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_cut_before_final.jsonl"), errProcessExited, "", time.Now())
	if len(results) != 1 || results[0].GaveUp || !results[0].First {
		t.Fatalf("cut before final, session on disk: want TurnFailed (resumable): %+v", results)
	}

	a2, _ := newTestAgent(t)
	var results2 []contract.TurnResult
	a2.OnTurn(func(tr contract.TurnResult) { results2 = append(results2, tr) })
	c2 := &conversation{Key: "dsh-1766000000-14", Job: "dsh-1766000000-14", Folder: repo, firstDone: make(chan struct{})}
	a2.retain(c2)
	a2.renderFirstTurn(c2, loadFixture(t, "turn_cut_before_final.jsonl"), errProcessExited, "", time.Now())
	if len(results2) != 1 || !results2[0].GaveUp || !results2[0].First {
		t.Fatalf("cut before final, nothing on disk: want TurnGaveUp: %+v", results2)
	}
}

// A later turn must never start a fresh session without the brief: no session
// id known → the batch is abandoned, not run.
func TestRunBatchWithoutSessionIDNeverStartsFresh(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	key := "dsh-1766000000-15"
	repo := filepath.Join(a.home, "repo")
	c := &conversation{Key: key, Job: key, Folder: repo, SessionID: "", firstDone: make(chan struct{})}
	a.retain(c)
	got := a.RunBatch(key, []turnspine.Entry{{ID: "m1", Thread: "4944", Text: "hello"}})
	if got != turnspine.TurnAbandon {
		t.Fatalf("no session id: want TurnAbandon (never a fresh session without the brief), got %d", got)
	}
	if c.SessionID != "" {
		t.Fatalf("a fresh session must not have been started: %q", c.SessionID)
	}
}

// Pure: the output decides — no `final` event means not finished, even with
// a session line present; an empty output (silent Node) is not finished either.
func TestParseEventsNotFinishedWithoutFinal(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_cut_before_final.jsonl"))
	if r.Session == "" {
		t.Fatal("the session line is there")
	}
	if err := r.Err(); err == nil {
		t.Fatal("output cut before `final`: the turn is NOT finished, whatever the exit code")
	}
	if r2 := ParseEvents(""); r2.Err() == nil {
		t.Fatal("empty output (silent no-op) is not finished either")
	}
	if r3 := ParseEvents(loadFixture(t, "turn_success.jsonl")); r3.Err() != nil {
		t.Fatalf("final completed: finished: %v", r3.Err())
	}
}
