package claude

// At the `SessionStart` of a `claude --bg` session, the table does not know its
// job yet (it is only known when the CLI returns, ~2 s after the hook). The hook
// environment carries `CLAUDE_JOB_DIR`, and
// `~/.claude/jobs/<job>/state.json` already has the name set by `-n`
// (`agora-<action>-<role>`): the session carries its action number in its
// declaration. Without it, nothing changes (attachment when the action returns).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

const (
	birthJob = "5ee8c8f2"
	birthKey = "5ee8c8f2-d20e-440f-b42f-dc4c075ffcaf"
)

// jobState: writes the job's `state.json` (raw content).
func jobState(t *testing.T, root, job, contents string) {
	t.Helper()
	d := filepath.Join(root, "jobs", job)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "state.json"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The action number comes from the `name` of the job state, if it has the shape
// of a spawn; otherwise 0 and the reason.
func TestJobAction(t *testing.T) {
	r := t.TempDir()
	jobState(t, r, birthJob, `{"name": "agora-1050-accueil-lot-2", "state": "working"}`)
	if n, reason := JobAction(r, birthJob, birthKey); n != 1050 || reason != "" {
		t.Errorf("%d %q", n, reason)
	}
	jobState(t, r, "aaaa0001", `{"name": "agora-7"}`)
	if n, _ := JobAction(r, "aaaa0001", "aaaa0001-x"); n != 7 {
		t.Errorf("nom sans rôle : %d", n)
	}
	jobState(t, r, "aaaa0002", `{"state": "working"}`)
	jobState(t, r, "aaaa0003", `{"name": "Expert Agora"}`)
	jobState(t, r, "aaaa0004", `{"name": "agora-relais"}`)
	jobState(t, r, "aaaa0005", `pas du json`)
	jobState(t, r, "aaaa0006", `{"name": "agora-12-x", "intent": "`+strings.Repeat("x", maxJobState)+`"}`)
	cases := []struct{ job, key, reason string }{
		{"aaaa0002", "aaaa0002-x", "has no name"},
		{"aaaa0003", "aaaa0003-x", "is not a spawn name"},
		{"aaaa0004", "aaaa0004-x", "is not a spawn name"},
		{"aaaa0005", "aaaa0005-x", "unreadable"},
		{"aaaa0006", "aaaa0006-x", "too large"},
		{"aaaa0009", "aaaa0009-x", "no state.json"},
		// A CLAUDE_JOB_DIR inherited from another conversation: not the key's prefix.
		{birthJob, "ffff0000-0000-0000-0000-000000000000", "outside session key"},
		{"../x", "../x-1", "unreadable"},
		{"", birthKey, "unreadable"},
	}
	for _, x := range cases {
		n, reason := JobAction(r, x.job, x.key)
		if n != 0 || !strings.Contains(reason, x.reason) {
			t.Errorf("%+v : %d %q", x, n, reason)
		}
	}
}

// FixSignal sets the action number of a `--bg` session unknown to the
// table, at startup, and logs it; otherwise fallback (nothing set).
func TestFixSignalBirth(t *testing.T) {
	c, _ := ancestryBench(t)
	var journal []string
	c.Journal = func(l string) { journal = append(journal, l) }
	jobState(t, c.root, birthJob, `{"name": "agora-1050-accueil-lot-2"}`)
	sig := c.FixSignal(contract.Signal{Tool: "claude-code", Key: birthKey, PID: 10, WithPID: true,
		Source: "startup", Job: birthJob})
	if sig.Action != 1050 {
		t.Errorf("action : %d", sig.Action)
	}
	if len(journal) != 1 || journal[0] != "claude : naissance : action 1050 (CLAUDE_JOB_DIR, job 5ee8c8f2)" {
		t.Errorf("journal : %q", journal)
	}
	// Fallback: a job without state, a name of another shape — the session goes
	// without an action, the path taken is in the log.
	journal = nil
	sig = c.FixSignal(contract.Signal{Tool: "claude-code", Key: "abab0000-0000", PID: 10, WithPID: true,
		Source: "startup", Job: "abab0000"})
	if sig.Action != 0 || len(journal) != 1 ||
		!strings.HasPrefix(journal[0], "claude : unknown spawn origin at startup (no state.json") {
		t.Errorf("%d %q", sig.Action, journal)
	}
	// Outside startup (resume, compaction: the session is already attached), without
	// a job (terminal): nothing is read or logged.
	journal = nil
	for _, s := range []contract.Signal{
		{Tool: "claude-code", Key: birthKey, PID: 10, WithPID: true, Source: "resume", Job: birthJob},
		{Tool: "claude-code", Key: birthKey, PID: 20, WithPID: true, Source: "startup"},
	} {
		if a := c.FixSignal(s).Action; a != 0 {
			t.Errorf("%+v : %d", s, a)
		}
	}
	if len(journal) != 0 {
		t.Errorf("journal : %q", journal)
	}
	// A conversation the table already knows does not re-read the job state.
	c.recordLaunched(birthJob, birthKey, contract.Launch{Folder: "/d", Name: "n", Role: "r",
		Permission: "bypassPermissions"}, "claude")
	journal = nil
	if a := c.FixSignal(contract.Signal{Tool: "claude-code", Key: birthKey, PID: 10, WithPID: true,
		Source: "startup", Job: birthJob}).Action; a != 0 || len(journal) != 0 {
		t.Errorf("table : %d %q", a, journal)
	}
}

// The hook shim passes the job from `CLAUDE_JOB_DIR` in the signal, without
// judging it.
func TestJobSessionSignal(t *testing.T) {
	m := &simulatedMachine{liveOnes: map[int]bool{}}
	sig := sessionSignal(map[string]any{"session_id": birthKey, "cwd": "/d", "source": "startup", "permission_mode": "default"},
		map[string]string{"CLAUDE_PID": "42", "CLAUDE_JOB_DIR": "/home/u/.claude/jobs/5ee8c8f2"}, m)
	if sig.Job != birthJob || sig.View()["job"] != birthJob {
		t.Errorf("%+v", sig)
	}
	sig = sessionSignal(map[string]any{"session_id": birthKey, "cwd": "/d", "permission_mode": "default"},
		map[string]string{"CLAUDE_PID": "42"}, m)
	if _, ok := sig.View()["job"]; ok || sig.Job != "" {
		t.Errorf("%+v", sig)
	}
}
