package pi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// cutLastEvent: the recorded turn output without its last line — what a
// turn killed mid-write leaves in the output file (no agent_settled).
func cutLastEvent(t *testing.T, fixture string) string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(loadFixture(t, fixture), "\n"), "\n")
	if !strings.Contains(lines[len(lines)-1], `"type":"agent_settled"`) {
		t.Fatalf("fixture %s does not end on agent_settled: %s", fixture, lines[len(lines)-1])
	}
	return strings.Join(lines[:len(lines)-1], "\n") + "\n"
}

// readoptCase: a persisted turn found at connector startup, with its
// output files on disk, concluded through the real re-adoption path
// (ConcludeTurn).
type readoptCase struct {
	name         string
	first        bool
	fixture      string
	cut          bool
	wantTurnFail bool // a TurnFailed is reported (messages kept, requeued)
	wantFirst    bool // the reported TurnFailed is the first turn
	wantAck      bool // the messages are acknowledged (turn done, not re-run)
}

func runReadopt(t *testing.T, tc readoptCase) {
	t.Helper()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "pi-1766000000-1"
	if tc.first {
		seedSessionFile(t, a, key) // the session file exists once Pi ran
	}
	output := filepath.Join(a.turnsFolder, "readopt.out")
	errsPath := filepath.Join(a.turnsFolder, "readopt.err")
	if err := os.MkdirAll(a.turnsFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	content := loadFixture(t, tc.fixture)
	if tc.cut {
		content = cutLastEvent(t, tc.fixture)
	}
	if err := os.WriteFile(output, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(errsPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := &conversation{Key: key, Job: key, Folder: "/repo", firstDone: make(chan struct{})}
	c.Persisted = &persistedTurn{
		PID: 4242, Start: "1", Output: output, Errors: errsPath,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		First:     tc.first, Messages: []string{"191977"},
	}
	a.retain(c)
	// the real re-adoption path
	a.concludeTurn(c)
	if c.Persisted != nil {
		t.Fatal("the persisted record was not consumed")
	}
	var failures []contract.TurnResult
	for _, r := range results {
		if r.Cause != "" {
			failures = append(failures, r)
		}
	}
	if tc.wantTurnFail {
		if len(failures) != 1 {
			t.Fatalf("want one TurnFailed: %+v", results)
		}
		if failures[0].First != tc.wantFirst || failures[0].GaveUp || failures[0].Key != key {
			t.Fatalf("TurnResult: %+v", failures[0])
		}
		if !strings.Contains(failures[0].Cause, "not finished") {
			t.Fatalf("cause: %q", failures[0].Cause)
		}
	} else if len(failures) != 0 {
		t.Fatalf("no failure expected: %+v", results)
	}
	if tc.wantAck && (len(c.ToAcknowledge) != 1 || c.ToAcknowledge[0] != "191977") {
		t.Fatalf("messages not acknowledged: %v", c.ToAcknowledge)
	}
	if !tc.wantAck && len(c.ToAcknowledge) != 0 {
		t.Fatalf("messages acknowledged though the turn is not finished: %v", c.ToAcknowledge)
	}
	if tc.first {
		select {
		case <-c.firstDone:
		case <-time.After(5 * time.Second): // safety net only
			t.Fatal("firstDone not signaled")
		}
	}
}

// A Pi turn that finished during a connector restart counts as done: its
// messages are acknowledged, not re-run — later turn and first turn.
func TestConcludeTurnReadoptedFinished(t *testing.T) {
	t.Parallel()
	runReadopt(t, readoptCase{name: "later turn", fixture: "turn_success.jsonl", wantAck: true})
	runReadopt(t, readoptCase{name: "first turn", first: true, fixture: "turn_success.jsonl"})
}

// An output cut before Pi's last event (agent_settled) is not a finished turn:
// its messages are kept (TurnFailed, not acknowledged) — later turn and
// first turn.
func TestConcludeTurnReadoptedCut(t *testing.T) {
	t.Parallel()
	runReadopt(t, readoptCase{name: "later turn, cut", fixture: "turn_success.jsonl", cut: true, wantTurnFail: true})
	runReadopt(t, readoptCase{name: "first turn, cut", first: true, fixture: "turn_success.jsonl", cut: true, wantTurnFail: true, wantFirst: true})
}

// A 429 that finally failed stays a quota refusal when readopted (no
// TurnFailed, no acknowledgement — the plan window is reported instead).
func TestConcludeTurnReadopted429(t *testing.T) {
	t.Parallel()
	runReadopt(t, readoptCase{name: "later turn, 429", fixture: "turn_429_final.jsonl"})
}
