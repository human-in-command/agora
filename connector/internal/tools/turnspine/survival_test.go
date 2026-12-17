package turnspine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTurnTail(t *testing.T) {
	t.Parallel()
	if got := TurnTail(0, "", "", false); got != TurnMissing {
		t.Fatalf("no pid: %v", got)
	}
	if got := TurnTail(42, "s", "s", true); got != FollowTurn {
		t.Fatalf("alive, same start: %v", got)
	}
	if got := TurnTail(42, "s", "other", true); got != ReadTurn {
		t.Fatalf("alive, other start: %v", got)
	}
	if got := TurnTail(42, "s", "s", false); got != ReadTurn {
		t.Fatalf("not alive: %v", got)
	}
}

// The persisted record is on-disk state: the JSON field names are the
// contract with the connectors already deployed — they do not change.
func TestPersistedJSONFields(t *testing.T) {
	t.Parallel()
	raw := `{"pid":12345,"start":"424242","output":"o.out","errors":"e.err",` +
		`"output_dir":"x.dir","started_at":"2026-01-02T03:04:05Z","detached":true,"first":true,"messages":["77"]}`
	var p Persisted
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.PID != 12345 || p.Start != "424242" || p.Output != "o.out" || p.Errors != "e.err" ||
		p.OutputDir != "x.dir" || p.StartedAt != "2026-01-02T03:04:05Z" || !p.Detached || !p.First ||
		len(p.Messages) != 1 || p.Messages[0] != "77" {
		t.Fatalf("parsed: %+v", p)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"pid", "start", "output", "errors", "output_dir", "started_at", "detached", "first", "messages"} {
		if _, ok := back[k]; !ok {
			t.Errorf("field %q missing from %s", k, b)
		}
	}
}

type fpTurn struct {
	pid int
	out string
}

func (t *fpTurn) Finished() <-chan struct{}          { return nil }
func (t *fpTurn) Result() (string, error)            { return "", nil }
func (t *fpTurn) Errors() string                     { return "" }
func (t *fpTurn) Active() bool                       { return false }
func (t *fpTurn) Stop() error                        { return nil }
func (t *fpTurn) Fingerprint() (int, string, string) { return t.pid, t.out, "" }

func TestSameTurn(t *testing.T) {
	t.Parallel()
	if SameTurn(nil, &Persisted{}) {
		t.Fatal("nil turn is never the persisted one")
	}
	if !SameTurn(&fpTurn{pid: 7, out: "o"}, &Persisted{PID: 7, Output: "o"}) {
		t.Fatal("same pid and output: the same turn")
	}
	if SameTurn(&fpTurn{pid: 8, out: "o"}, &Persisted{PID: 7, Output: "o"}) {
		t.Fatal("different pid: not the same turn")
	}
}

func TestTurnUnitName(t *testing.T) {
	t.Parallel()
	n := TurnUnitName("pi", "pi-1-1")
	if !strings.HasPrefix(n, "odea-pi-pi-1-1-") {
		t.Fatalf("unit name: %q", n)
	}
	if TurnUnitName("pi", "pi-1-1") == n {
		t.Fatal("unit names must be unique")
	}
}

func TestCommandOutsideGroup(t *testing.T) {
	t.Parallel()
	argv := []string{"pi", "--mode", "json"}
	if cmd, detached := CommandOutsideGroup(nil, argv, "u"); detached || strings.Join(cmd, " ") != "pi --mode json" {
		t.Fatalf("no service: %v %v", cmd, detached)
	}
	off := func(cmd []string, unit string) []string {
		if unit != "u" {
			t.Errorf("unit: %q", unit)
		}
		return []string{"systemd-run", "--scope", "odea-" + unit}
	}
	cmd, detached := CommandOutsideGroup(off, argv, "u")
	if !detached || cmd[0] != "systemd-run" {
		t.Fatalf("wrapped: %v %v", cmd, detached)
	}
	// a service that does not wrap: the command goes as-is, not detached
	same := func(cmd []string, _ string) []string { return cmd }
	if cmd, detached := CommandOutsideGroup(same, argv, "u"); detached || cmd[0] != "pi" {
		t.Fatalf("identity service: %v %v", cmd, detached)
	}
}

func TestOutputPaths(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	so, se, err := OutputPaths(filepath.Join(d, "pi-tours"), "odea-pi-a b-1")
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(d, "pi-tours")
	if so != base+"/odea-pi-a_b-1.out" || se != base+"/odea-pi-a_b-1.err" {
		t.Fatalf("paths: %q %q", so, se)
	}
	if _, err := os.Stat(base); err != nil {
		t.Fatalf("turns root created: %v", err)
	}
}

// recConv: a Record with the two BaseConv methods the adapters add (first-turn
// pending, last tool).
type recConv struct {
	Record
	pending  bool
	lastTool string
}

func (c *recConv) SpineFirstPending() bool   { return c.pending }
func (c *recConv) SpineLastTool() string     { return c.lastTool }
func (c *recConv) SetSpineLastTool(t string) { c.lastTool = t }

// TestConcludeTurnFirstRunsHooksWithoutLock: a first turn taken back after a
// restart runs AfterFirst then AfterTurn, both with no lock held — the same
// order as FollowFirstTurn — also when the session was terminated meanwhile.
func TestConcludeTurnFirstRunsHooksWithoutLock(t *testing.T) {
	t.Parallel()
	for _, terminated := range []bool{false, true} {
		tmp := t.TempDir()
		out := filepath.Join(tmp, "turn.out")
		errsF := filepath.Join(tmp, "turn.err")
		if err := os.WriteFile(out, []byte("noise\n"+`{"type":"result","subtype":"success","result":"pong","session_id":"ses_0123456789ab"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(errsF, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		core := NewCore[*recConv]("toolx", nil, nil, nil)
		core.FileState = filepath.Join(tmp, "state.json")
		conv := &recConv{Record: Record{Key: "k1", Job: "k1", FirstDone: make(chan struct{})}}
		conv.SetSpineTerminated(terminated)
		conv.SetSpineAwaitsFirst(true)
		conv.SetSpinePersisted(&Persisted{Output: out, Errors: errsF, StartedAt: NowISO(), First: true})
		core.Convs["k1"] = conv
		core.CollectFacts = func(c *recConv, output, errs string) Facts {
			return Facts{Tool: "toolx", Settled: true, Text: "pong", Session: "ses_0123456789ab"}
		}
		core.Resumable = func(c *recConv) bool { return false }

		var afterFirst, afterTurn int
		var firstFree, turnFree bool
		core.AfterFirst = func(c *recConv) {
			afterFirst++
			firstFree = core.Mu.TryLock() // succeeds only if the hook runs unlocked
			if firstFree {
				core.Mu.Unlock()
			}
		}
		core.AfterTurn = func(c *recConv) {
			afterTurn++
			turnFree = core.Mu.TryLock()
			if turnFree {
				core.Mu.Unlock()
			}
		}

		ConcludeTurn(&core, conv)
		if afterFirst != 1 || afterTurn != 1 {
			t.Fatalf("terminated=%v: AfterFirst=%d AfterTurn=%d, want 1 and 1", terminated, afterFirst, afterTurn)
		}
		// the first-done signal ran (bookkeeping, under the lock at the call
		// site — here structural), the hook ran with no lock held
		select {
		case <-conv.FirstDone:
		default:
			t.Fatalf("terminated=%v: FirstDone was not signaled", terminated)
		}
		if !firstFree || !turnFree {
			t.Fatalf("terminated=%v: a hook ran with the lock held (firstFree=%v turnFree=%v)", terminated, firstFree, turnFree)
		}
		if conv.SpinePersisted() != nil {
			t.Fatalf("terminated=%v: the persisted turn was not cleared", terminated)
		}
	}
}

// TestWithErrorsKeepsStderrOnce: when the cause already comes from the stderr
// end, WithErrors does not append it a second time.
func TestWithErrorsKeepsStderrOnce(t *testing.T) {
	t.Parallel()
	cause := errors.New("toolx: Cannot use this model: demo/nope-1.1")
	err := WithErrors(fmt.Errorf("%w (exit status 1)", cause), "Cannot use this model: demo/nope-1.1\n")
	if strings.Contains(err.Error(), "; stderr:") {
		t.Fatalf("the stderr end is appended although the cause already carries it: %q", err.Error())
	}
	other := WithErrors(errors.New("toolx: boom"), "line one\nline two\n")
	if !strings.Contains(other.Error(), "; stderr:") {
		t.Fatalf("a distinct stderr end is still appended: %q", other.Error())
	}
}

// blockingTurn: a turn that never finishes (Result blocks), so the persisted
// record stays in place while the test reads it.
type blockingTurn struct{ done chan struct{} }

func (t *blockingTurn) Finished() <-chan struct{}          { return t.done }
func (t *blockingTurn) Result() (string, error)            { <-t.done; return "", nil }
func (t *blockingTurn) Errors() string                     { return "" }
func (t *blockingTurn) Active() bool                       { return true }
func (t *blockingTurn) Stop() error                        { return nil }
func (t *blockingTurn) Fingerprint() (int, string, string) { return 4242, "", "" }

// TestLaunchTurnRecordsPromptFile: the prompt file path goes to LaunchTurn,
// which hands it to Memorize — recorded on the persisted turn before the first
// turn can end, so it is deleted with the turn's outputs even if the turn ends
// at once.
func TestLaunchTurnRecordsPromptFile(t *testing.T) {
	tmp := t.TempDir()
	pf := filepath.Join(tmp, "turn.prompt")
	if err := os.WriteFile(pf, []byte("prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	core := NewCore[*recConv]("toolx", nil, nil, nil)
	core.FileState = filepath.Join(tmp, "state.json")
	core.Wrap = func(argv []string, _ *[]string) []string { return argv }
	core.CollectFacts = func(_ *recConv, _, _ string) Facts { return Facts{} }
	core.Resumable = func(_ *recConv) bool { return false }
	conv := &recConv{Record: Record{Key: "k1", Job: "k1", FirstDone: make(chan struct{})}}
	conv.SetSpineAwaitsFirst(true)
	core.Convs["k1"] = conv
	bt := &blockingTurn{done: make(chan struct{})}
	core.Start = func(_ []string, _ string, _ []string) (Turn, error) { return bt, nil }
	core.LaunchFile = nil
	if _, err := LaunchTurn(&core, conv, []string{"/bin/tool"}, tmp, nil, pf); err != nil {
		t.Fatal(err)
	}
	ev := conv.SpinePersisted()
	if ev == nil || ev.PromptFile != pf {
		t.Fatalf("persisted = %+v, want PromptFile %q", ev, pf)
	}
	close(bt.done) // let the background follow finish before the test ends
	core.Jobs.Wait()
}

// TestRunBatchDeletesPromptFileOnFailure: when the turn fails to start, the
// batch's prompt file is deleted (the old adapter did it in both failure cases).
func TestRunBatchDeletesPromptFileOnFailure(t *testing.T) {
	tmp := t.TempDir()
	pf := filepath.Join(tmp, "turn.prompt")
	if err := os.WriteFile(pf, []byte("prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	core := NewCore[*recConv]("toolx", nil, nil, nil)
	core.FileState = filepath.Join(tmp, "state.json")
	core.Wrap = func(argv []string, _ *[]string) []string { return argv }
	conv := &recConv{Record: Record{Key: "k1", Job: "k1", FirstDone: make(chan struct{})}}
	core.Convs["k1"] = conv
	core.PrepareTurn = func(key string, batch []Entry) (TurnPrep[*recConv], int, bool) {
		return TurnPrep[*recConv]{Conv: conv, Folder: tmp, Argv: []string{"/bin/tool"}, PromptFile: pf}, 0, true
	}
	core.Start = func(_ []string, _ string, _ []string) (Turn, error) { return nil, errors.New("no binary") }
	core.LaunchFile = nil
	r := RunBatch(&core, "k1", []Entry{{ID: "1", Text: "hi"}})
	if r.Outcome != TurnFailed {
		t.Fatalf("outcome = %d, want TurnFailed", r.Outcome)
	}
	if _, err := os.Stat(pf); !os.IsNotExist(err) {
		t.Fatal("the prompt file was not deleted on the failed start")
	}
}
