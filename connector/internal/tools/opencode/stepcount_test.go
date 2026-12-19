package opencode

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

const stepLine = `{"type":"step_finish","sessionID":"ses_ddb8e0868ffeBclhD2W7x4zASZ","part":{"type":"step-finish","reason":"tool-calls","tokens":{"total":100,"input":10,"output":4,"reasoning":1,"cache":{"write":0,"read":85}},"cost":0}}` + "\n"

func countTestTurn(t *testing.T) (*Agent, *conversation, *persistedTurn, string) {
	t.Helper()
	a := newTestAgent()
	a.FileState = filepath.Join(t.TempDir(), "opencode.json")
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
	a.settleCount(c, turnKey(ev), string(b))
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
	a.settleCount(c, turnKey(ev), string(b))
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
	a.settleCount(c, turnKey(ev), stepLine+stepLine[:40])
	if c.Tokens.Requests != 1 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// A turn found dead at startup, never watched: its whole output is counted once.
func TestUnwatchedTurnIsCountedAtItsEnd(t *testing.T) {
	a, c, ev, _ := countTestTurn(t)
	a.settleCount(c, turnKey(ev), stepLine+stepLine)
	if c.Tokens.Requests != 2 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// The state of the PREVIOUS turn is closed, and this turn's count was never
// opened (the connector fell before its watcher, or it was already running at
// the update): it is counted whole, never skipped.
func TestNeverOpenedTurnAfterAClosedOneIsCounted(t *testing.T) {
	a, c, ev, _ := countTestTurn(t)
	a.openCount(c, ev)
	a.settleCount(c, turnKey(ev), stepLine)
	next := &persistedTurn{PID: 2, Output: "/x/next.out", StartedAt: "2026-12-19T11:00:00Z"}
	a.settleCount(c, turnKey(next), stepLine+stepLine)
	if c.Tokens.Requests != 3 || c.Tokens.Turns != 2 {
		t.Fatalf("the second turn must be counted: %+v", c.Tokens)
	}
	a.settleCount(c, turnKey(next), stepLine+stepLine) // and still once
	if c.Tokens.Requests != 3 || c.Tokens.Turns != 2 {
		t.Fatalf("counted twice: %+v", c.Tokens)
	}
}

// An open count of ANOTHER turn (a previous attempt) never lends its offset.
func TestOpenCountOfAnotherTurnIsLeftAside(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine+stepLine+stepLine)
	a.countProgress(c, ev) // 3 steps counted, count still open
	next := &persistedTurn{PID: 2, Output: "/x/other.out", StartedAt: "2026-12-19T12:00:00Z"}
	a.settleCount(c, turnKey(next), stepLine)
	if c.Tokens.Requests != 4 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// Settling the same turn twice (a restart between the settling and the erasing of
// the persisted turn) counts it once.
func TestSettlingTwiceCountsOnce(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	a.openCount(c, ev)
	appendTo(t, out, stepLine+stepLine)
	b, _ := os.ReadFile(out)
	a.settleCount(c, turnKey(ev), string(b))
	// the connector falls, restarts, finds the dead turn again
	var back conversation
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	a.settleCount(&back, turnKey(ev), string(b))
	if back.Tokens.Requests != 2 || back.Tokens.Turns != 1 {
		t.Fatalf("counted twice: %+v", back.Tokens)
	}
}

// The state is persisted and read back; a conversation saved before the field
// existed reads as no state.
func TestCountedStateRoundTrip(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine)
	a.countProgress(c, ev)
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back conversation
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Counted == nil || back.Counted.Steps != 1 || back.Counted.Offset == 0 || back.Counted.Key != turnKey(ev) {
		t.Fatalf("state lost: %+v", back.Counted)
	}
	var old conversation
	if err := json.Unmarshal([]byte(`{"tokens":{"input":5,"requests":1}}`), &old); err != nil || old.Counted != nil {
		t.Fatalf("old record: %v %+v", err, old.Counted)
	}
}

// A line cut at one look and completed at the next is counted once, at the second.
func TestCutLineCompletedIsCountedOnce(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	appendTo(t, out, stepLine[:60])
	a.countProgress(c, ev)
	if c.Tokens != nil && c.Tokens.Requests != 0 {
		t.Fatalf("a cut line is not a step: %+v", c.Tokens)
	}
	appendTo(t, out, stepLine[60:])
	a.countProgress(c, ev)
	a.countProgress(c, ev)
	if c.Tokens.Requests != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// The pure reader resets on another turn's key and on a shorter output.
func TestAdvanceResets(t *testing.T) {
	st, r := advance(nil, "k1", stepLine+stepLine, false)
	if r.Steps != 2 || st.Steps != 2 {
		t.Fatalf("%+v %+v", st, r)
	}
	_, r = advance(st, "k2", stepLine, false) // another turn: from its start
	if r.Steps != 1 {
		t.Fatalf("another key: %+v", r)
	}
	_, r = advance(st, "k1", stepLine, false) // a shorter output: restarted
	if r.Steps != 1 {
		t.Fatalf("shorter output: %+v", r)
	}
	st2, r := advance(st, "k1", stepLine+stepLine+stepLine, false) // only the new one
	if r.Steps != 1 || st2.Steps != 3 {
		t.Fatalf("growth: %+v %+v", st2, r)
	}
}

// The watcher and the end of the turn at the same time never count a step twice
// (run with -race).
func TestWatcherAgainstSettle(t *testing.T) {
	a, c, ev, out := countTestTurn(t)
	a.openCount(c, ev)
	for i := 0; i < 20; i++ {
		appendTo(t, out, stepLine)
	}
	b, _ := os.ReadFile(out)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				a.countProgress(c, ev)
			}
		}()
	}
	a.settleCount(c, turnKey(ev), string(b))
	wg.Wait()
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if c.Tokens.Requests != 20 || c.Tokens.Turns != 1 {
		t.Fatalf("%+v", c.Tokens)
	}
}

// An unnamed turn never recounts a closed count.
func TestEmptyKeyOnAClosedCountDoesNothing(t *testing.T) {
	a, c, ev, _ := countTestTurn(t)
	a.openCount(c, ev)
	a.settleCount(c, turnKey(ev), stepLine)
	a.settleCount(c, "", stepLine+stepLine)
	if c.Tokens.Requests != 1 || c.Tokens.Turns != 1 {
		t.Fatalf("recounted: %+v", c.Tokens)
	}
}

// The key told by the base is used once and forgotten: a later turn never
// inherits it.
func TestSettlingKeyIsUsedOnce(t *testing.T) {
	a, c, ev, _ := countTestTurn(t)
	a.noteSettling(c, ev)
	a.noteResult(c, Result{}, stepLine)
	if c.settling != "" {
		t.Fatalf("a stale key is left behind: %q", c.settling)
	}
	if c.Counted == nil || c.Counted.Key != turnKey(ev) || c.Tokens.Requests != 1 {
		t.Fatalf("%+v %+v", c.Counted, c.Tokens)
	}
}

// The key is written and read under the agent's lock (run with -race).
func TestSettlingKeyIsLocked(t *testing.T) {
	a, c, ev, _ := countTestTurn(t)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			a.noteSettling(c, ev)
		}
	}()
	for i := 0; i < 50; i++ {
		a.noteResult(c, Result{}, "")
	}
	wg.Wait()
}

// The base reaches the adapter's hook through the shared core.
func TestSettlingHookIsWired(t *testing.T) {
	a, c, ev, _ := countTestTurn(t)
	var spine turnspine.Spine[*conversation] = &a.Core
	k, ok := any(spine).(turnspine.TurnSettling[*conversation])
	if !ok {
		t.Fatal("the core must offer the settling hook")
	}
	k.SpineSettling(c, ev)
	if c.settling != turnKey(ev) {
		t.Fatalf("hook not wired: %q", c.settling)
	}
}
