package turnspine

import (
	"encoding/json"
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
		`"output_dir":"x.dir","started_at":"2026-01-02T03:04:05Z","detached":true,"first":true,"messages":["191977"]}`
	var p Persisted
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.PID != 12345 || p.Start != "424242" || p.Output != "o.out" || p.Errors != "e.err" ||
		p.OutputDir != "x.dir" || p.StartedAt != "2026-01-02T03:04:05Z" || !p.Detached || !p.First ||
		len(p.Messages) != 1 || p.Messages[0] != "191977" {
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
