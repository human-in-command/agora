package opencode

import (
	"agora/connector/internal/contract"
	"os"
	"path/filepath"
	"testing"
)

const stepLine = `{"type":"step_finish","sessionID":"ses_ddb8e0868ffeBclhD2W7x4zASZ","part":{"type":"step-finish","reason":"tool-calls","tokens":{"total":100,"input":10,"output":4,"reasoning":1,"cache":{"write":0,"read":85}},"cost":0}}` + "\n"

func countTestTurn(t *testing.T) (*Agent, *conversation, *persistedTurn, string) {
	t.Helper()
	a := newTestAgent()
	c := a.newConv("job", "/repo", contract.Launch{}, "", "")
	out := filepath.Join(t.TempDir(), "t.out")
	if err := os.WriteFile(out, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return a, c, &persistedTurn{PID: 1, Output: out, StartedAt: "2026-12-19T10:00:00Z"}, out
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// A step is counted as soon as it is written, not when the turn ends.
func TestStepsAreCountedWhileTheTurnRuns(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine)
	a.countProgress(c, ev)
	if c.Tokens == nil || c.Tokens.Requests != 1 || c.Tokens.Input != 10 {
		t.Fatalf("one step mid-turn: %+v", c.Tokens)
	}
	a.countProgress(c, ev) // nothing new: nothing added
	appendTo(t, out, stepLine)
	a.countProgress(c, ev)
	if c.Tokens.Requests != 2 {
		t.Fatalf("two steps: %+v", c.Tokens)
	}
}

// The end of the turn adds only what lies beyond what was counted, and counts
// the turn once.
func TestTurnEndDoesNotCountAgain(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine+stepLine)
	a.countProgress(c, ev)
	appendTo(t, out, stepLine) // written after the last look
	b, _ := os.ReadFile(out)
	a.settleCount(c, string(b))
	if c.Tokens.Requests != 3 || c.Tokens.Input != 30 || c.Tokens.Turns != 1 {
		t.Fatalf("three steps, one turn: %+v", c.Tokens)
	}
	a.countProgress(c, ev) // a late look of the watcher adds nothing
	if c.Tokens.Requests != 3 {
		t.Fatalf("late look: %+v", c.Tokens)
	}
}

// A connector restarted mid-turn keeps the count: the persisted state resumes
// where it stopped.
func TestCountSurvivesARestart(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine)
	a.countProgress(c, ev)
	// "restart": the same persisted state, a fresh watcher
	appendTo(t, out, stepLine)
	a.countProgress(c, ev)
	b, _ := os.ReadFile(out)
	a.settleCount(c, string(b))
	if c.Tokens.Requests != 2 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// An interrupted turn keeps the steps it finished; a half-written line is not counted.
func TestInterruptedTurnKeepsItsSteps(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine+stepLine[:40])
	a.countProgress(c, ev)
	if c.Tokens.Requests != 1 {
		t.Fatalf("a cut line is not a step: %+v", c.Tokens)
	}
	a.settleCount(c, stepLine+stepLine[:40])
	if c.Tokens.Requests != 1 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// A turn found dead at startup, never watched: its whole output is counted once.
func TestUnwatchedTurnIsCountedAtItsEnd(t *testing.T) {
	a, c, _, _ := countTestTurn(t)
	a.settleCount(c, stepLine+stepLine)
	if c.Tokens.Requests != 2 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
	a.settleCount(c, stepLine) // the next, unwatched turn
	if c.Tokens.Requests != 3 || c.Tokens.Turns != 2 {
		t.Fatalf("%+v", c.Tokens)
	}
}
