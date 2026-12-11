package codex

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestLaunchRecordRoundTrip(t *testing.T) {
	c := trialCodex(t, nil)
	if _, ok := readLaunchRecord(c.mailboxes, trialThread); ok {
		t.Fatal("no record expected for a thread that was not spawned")
	}
	want := launchRecord{Role: "builder", Repository: "perso/agora", Action: 8685, Folder: "/tmp/x"}
	if err := writeLaunchRecord(c.mailboxes, trialThread, want); err != nil {
		t.Fatal(err)
	}
	got, ok := readLaunchRecord(c.mailboxes, trialThread)
	if !ok || got != want {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
}

// A project unticked in Agora is refused before anything starts; ticked, the spawn goes
// on to the daemon.
func TestLaunchFollowsProjectApproval(t *testing.T) {
	c := trialCodex(t, nil)
	exe := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(exe, []byte("not run"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.conf = pyjson.O("binaire", exe)
	started := false
	c.startDaemon = func() error { started = true; return errors.New("no daemon in this test") }
	folder := t.TempDir()
	launch := func() error {
		_, err := c.Launch(contract.Launch{Folder: folder, Instruction: "x"})
		return err
	}
	var r *contract.Refusal
	for name, checked := range map[string]func(string) bool{
		"no judge": nil,
		"unticked": func(string) bool { return false },
	} {
		c.WireApproval(checked)
		err := launch()
		if !errors.As(err, &r) || !strings.HasPrefix(r.Reason, contract.RefusalRepositoryNotApproved) || started {
			t.Fatalf("%s: err=%v started=%v", name, err, started)
		}
	}
	c.WireApproval(func(repo string) bool { return repo == folder })
	if err := launch(); err == nil || strings.Contains(err.Error(), contract.RefusalRepositoryNotApproved) {
		t.Fatalf("ticked project: %v", err)
	}
}

// The SessionStart hook declares a spawned thread with the role, repository
// and action written at spawn; a thread nobody spawned carries none.
func TestStartHookCarriesLaunchRecord(t *testing.T) {
	m := &trialMachine{argv: map[int][]string{os.Getppid(): {"/home/u/.local/bin/codex", "app-server"}}}
	c := trialCodex(t, m)
	if err := writeLaunchRecord(c.mailboxes, trialThread, launchRecord{Role: "builder", Repository: "perso/agora", Action: 42}); err != nil {
		t.Fatal(err)
	}
	svc := &trialService{response: map[string]any{}}
	c.Run("demarrer", readFixture(t, "hook-start.json"), nil, svc, &bytes.Buffer{}, &bytes.Buffer{})
	if len(svc.signals) != 1 {
		t.Fatalf("signals: %+v journal: %v", svc.signals, svc.journal)
	}
	s := svc.signals[0]
	if s.Role != "builder" || s.Repository != "perso/agora" || s.Action != 42 || s.Key != trialThread {
		t.Fatalf("signal: %+v", s)
	}

	other := trialCodex(t, m)
	svc2 := &trialService{response: map[string]any{}}
	other.Run("demarrer", readFixture(t, "hook-start.json"), nil, svc2, &bytes.Buffer{}, &bytes.Buffer{})
	if len(svc2.signals) != 1 || svc2.signals[0].Role != "" || svc2.signals[0].Action != 0 {
		t.Fatalf("unspawned thread: %+v", svc2.signals)
	}
}

func TestLaunchRefusals(t *testing.T) {
	c := trialCodex(t, nil)
	exe := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(exe, []byte("not run"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.conf = pyjson.O("binaire", exe) // any regular file: the folder checks come next
	for name, l := range map[string]contract.Launch{
		"relative folder": {Folder: "rel", Instruction: "x"},
		"missing folder":  {Folder: "/nonexistent-dir-for-test", Instruction: "x"},
	} {
		_, err := c.Launch(l)
		var r *contract.Refusal
		if err == nil || !errors.As(err, &r) {
			t.Fatalf("%s: want a refusal, got %v", name, err)
		}
	}
	var r *contract.Refusal
	if _, err := c.Terminate(map[string]any{"session_key": "../x"}); !errors.As(err, &r) {
		t.Fatalf("bad key: %v", err)
	}
	if got := c.LaunchCondition(nil); got == "" {
		t.Fatal("no installation must say why launch is unavailable")
	}
	if got := c.LaunchCondition(&contract.Installation{Binary: "/x/codex"}); got != "" {
		t.Fatalf("condition: %q", got)
	}
}

func TestSandboxPolicyKeepsNetwork(t *testing.T) {
	p := sandboxPolicy("/work/repo", "")
	if p["type"] != "workspaceWrite" || p["networkAccess"] != true {
		t.Fatalf("policy: %v", p)
	}
	if roots, _ := p["writableRoots"].([]string); len(roots) != 1 || roots[0] != "/work/repo" {
		t.Fatalf("roots: %v", p["writableRoots"])
	}
	if sandboxPolicy("/work/repo", "bypassPermissions")["type"] != "dangerFullAccess" {
		t.Fatal("bypass must drop the sandbox")
	}
}
