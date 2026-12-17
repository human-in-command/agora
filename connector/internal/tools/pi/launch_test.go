package pi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// seedSessionFile: writes a Pi session file for `key` in the agent's session
// store, as Pi writes it before a turn can fail.
func seedSessionFile(t *testing.T, a *Agent, key string) {
	t.Helper()
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "2026-01-01T00_00_00_000Z_" + key + ".jsonl"
	if err := os.WriteFile(filepath.Join(a.sessionsDir, name), []byte(loadFixture(t, "session_file.jsonl")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A failed first turn with a session file is TurnFailed, not TurnGaveUp:
// the session id is ours, the next message resumes the session.
func TestFirstTurnFailedSessionFilePresent(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "pi-1766000000-1"
	seedSessionFile(t, a, key)
	c := &conversation{Key: key, Job: key, Folder: "/repo", firstDone: make(chan struct{})}
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 {
		t.Fatalf("one turn result expected: %+v", results)
	}
	tr := results[0]
	if tr.GaveUp || !tr.First || tr.Key != key || tr.Cause == "" {
		t.Fatalf("file present: want TurnFailed (first, another attempt can come): %+v", tr)
	}
}

// Without a session file there is nothing to resume: the turn is given up.
func TestFirstTurnFailedNoSessionFile(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "pi-1766000000-2"
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := &conversation{Key: key, Job: key, Folder: "/repo", firstDone: make(chan struct{})}
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 || !results[0].GaveUp || !results[0].First || results[0].Key != key {
		t.Fatalf("no file: want TurnGaveUp (first): %+v", results)
	}
}

// A 429 on the first turn: reported as a quota window AND failed, not given
// up — the brief is in the session file, another attempt can come.
func TestFirstTurn429KeepsTheBrief(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	type plan struct {
		provider, window string
	}
	plans := make(chan plan, 1)
	a.OnPlanExhausted(func(provider, window string, _ time.Time, _ string) {
		plans <- plan{provider, window}
	})
	a.WireAccountProvider("openrouter")
	key := "pi-1766000000-3"
	seedSessionFile(t, a, key)
	c := &conversation{Key: key, Job: key, Folder: "/repo", firstDone: make(chan struct{})}
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 || results[0].GaveUp {
		t.Fatalf("a 429 first turn must not be given up (the brief is in the session file): %+v", results)
	}
	select {
	case p := <-plans:
		if p.provider != "openrouter" || p.window == "" {
			t.Fatalf("plan reported: %+v", p)
		}
	case <-time.After(5 * time.Second): // safety net only
		t.Fatal("the 429 was not reported as a quota window")
	}
}
