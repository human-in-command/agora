package operations

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

type fakeParentMachine struct {
	contract.Machine
	parents map[int]int
}

func (f fakeParentMachine) Parent(pid int) (int, error) {
	if p, ok := f.parents[pid]; ok {
		return p, nil
	}
	return 0, contract.NotSupported("parent")
}

func TestReadProcComm(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	pidDir := filepath.Join(tmp, "4242")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "comm"), []byte("python3-poller\n"), 0o644); err != nil {
		t.Fatalf("write comm: %v", err)
	}

	if got := readProcComm(tmp, 4242); got != "python3-poller" {
		t.Fatalf("readProcComm = %q, want python3-poller", got)
	}
	if got := readProcComm(tmp, 999999); got != "" {
		t.Fatalf("readProcComm missing = %q, want empty", got)
	}
	if got := readProcComm(tmp, 0); got != "" {
		t.Fatalf("readProcComm zero pid = %q, want empty", got)
	}

	// Long comm is truncated safely.
	longDir := filepath.Join(tmp, "4343")
	if err := os.MkdirAll(longDir, 0o755); err != nil {
		t.Fatalf("mkdir longDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(longDir, "comm"), []byte(strings.Repeat("a", 120)+"\n"), 0o644); err != nil {
		t.Fatalf("write long comm: %v", err)
	}
	if got := readProcComm(tmp, 4343); len(got) != maxCommLen {
		t.Fatalf("readProcComm long len = %d, want %d", len(got), maxCommLen)
	}
}

func TestFormatParentDiagnosticAndLiveProc(t *testing.T) {
	t.Parallel()

	if got := formatParentDiagnostic(0, "", false); got != "" {
		t.Fatalf("formatParentDiagnostic(false) = %q, want empty", got)
	}
	if got := formatParentDiagnostic(1234, "", true); got != ", ppid 1234" {
		t.Fatalf("formatParentDiagnostic(no comm) = %q, want ', ppid 1234'", got)
	}
	if got := formatParentDiagnostic(1234, "cron-poller", true); got != `, ppid 1234, parent_comm "cron-poller"` {
		t.Fatalf("formatParentDiagnostic(with comm) = %q", got)
	}

	if runtime.GOOS == "linux" {
		myPID := os.Getpid()
		myPPID := os.Getppid()
		m := fakeParentMachine{parents: map[int]int{myPID: myPPID}}
		ppid, comm, ok := parentProcessInfo(m, myPID, true)
		if !ok || ppid != myPPID {
			t.Fatalf("parentProcessInfo = (%d, %q, %v), want ppid=%d ok=true", ppid, comm, ok, myPPID)
		}
		if comm == "" {
			t.Fatalf("expected non-empty parent comm for ppid %d on Linux", myPPID)
		}
	}
}

func TestUnknownSessionLogsParentComm(t *testing.T) {
	t.Parallel()

	g, err := grammar.Embedded()
	if err != nil {
		t.Fatalf("load grammar: %v", err)
	}

	myPID := os.Getpid()
	myPPID := os.Getppid()
	var logs []string
	sv := &Service{
		API: func(method, path string, body any, session int64) (any, error) {
			return pyjson.O("sessions", []any{}), nil
		},
		Machine: fakeParentMachine{parents: map[int]int{myPID: myPPID}},
		Grammar: g,
		Journal: func(m string) { logs = append(logs, m) },
	}

	req := map[string]any{
		"v":       int64(g.Protocol),
		"command": "whoami",
		"args":    map[string]any{},
		"hints":   map[string]any{},
	}
	resp := sv.Handle(req, myPID, true)
	if code, _ := pyjson.Int(resp.Get("code")); code != grammar.REFUSAL {
		t.Fatalf("Handle code = %d, want refusal (%d)", code, grammar.REFUSAL)
	}

	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "unknown_session") {
		t.Fatalf("expected unknown_session in journal, got:\n%s", joined)
	}
	wantPPID := "ppid " + strconv.Itoa(myPPID)
	if !strings.Contains(joined, wantPPID) {
		t.Fatalf("expected %q in journal, got:\n%s", wantPPID, joined)
	}
	if runtime.GOOS == "linux" && !strings.Contains(joined, "parent_comm ") {
		t.Fatalf("expected parent_comm in journal on Linux, got:\n%s", joined)
	}
}
