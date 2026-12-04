package claude

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// Ending a spawn that never declared itself. The server designates the spawn
// (`sans_session`); the connector only trusts its spawn table: job known and not
// already stopped, otherwise refusal. The CLI is simulated.

// cliStop: records the commands run, returns the wanted code.
type cliStop struct {
	cmds [][]string
	code int
	err  string
}

func (c *cliStop) execute(cmd []string, _ string, _ []string, _ time.Duration) (int, string, string, error) {
	c.cmds = append(c.cmds, cmd)
	return c.code, "", c.err, nil
}

func bench510(t *testing.T) (*Claude, *cliStop) {
	b := newBench(t)
	cli := &cliStop{}
	b.c.runCmd = cli.execute
	return b.c, cli
}

func TestTerminateUndeclaredLaunch(t *testing.T) {
	c, cli := bench510(t)
	c.launchedList["abcdef12"] = &launchedConversation{Job: "abcdef12", Key: "k1", Folder: "/d", Binary: "/bin/claude"}
	r, err := c.Terminate(map[string]any{"job": "abcdef12", "binaire": "/bin/claude", "sans_session": true})
	if err != nil || r != "claude stop abcdef12" {
		t.Fatalf("%q %v", r, err)
	}
	// `claude stop` alone: never `rm`
	if len(cli.cmds) != 1 || strings.Join(cli.cmds[0], " ") != "/bin/claude stop abcdef12" {
		t.Errorf("commandes : %v", cli.cmds)
	}
	// the conversation leaves the wake-ups
	if !c.launchedList["abcdef12"].Terminated {
		t.Error("table : pas marquée terminée")
	}
}

// Negative proofs: job unknown to the table, already stopped, or malformed — no
// command is run.
func TestTerminateLaunchRefusal(t *testing.T) {
	c, cli := bench510(t)
	c.launchedList["abcdef12"] = &launchedConversation{Job: "abcdef12", Key: "k1", Terminated: true}
	cases := []struct {
		job, pattern string
	}{
		{"0123456789", "unknown"},
		{"abcdef12", "already stopped"},
		{"", "missing job ID"},
		{"../etc", "missing job ID"},
	}
	for _, x := range cases {
		_, err := c.Terminate(map[string]any{"job": x.job, "sans_session": true})
		if !isRefusal(err) || !strings.Contains(err.Error(), x.pattern) {
			t.Errorf("job %q : %v (refus attendu, « %s »)", x.job, err, x.pattern)
		}
	}
	if len(cli.cmds) != 0 {
		t.Errorf("commandes lancées malgré le refus : %v", cli.cmds)
	}
}

// Without `sans_session`, the path of a declared session does not change: a job
// outside the table is stopped as before.
func TestTerminateDeclaredSessionUnchanged(t *testing.T) {
	c, cli := bench510(t)
	r, err := c.Terminate(map[string]any{"job": "0123456789", "binaire": "/bin/claude"})
	if err != nil || r != "claude stop 0123456789" || len(cli.cmds) != 1 {
		t.Fatalf("%q %v %v", r, err, cli.cmds)
	}
}

// A failing `claude stop` is reported as a failure (no false "done") when a
// live process still carries the conversation, and it stays wakeable.
func TestTerminateLaunchStopFailure(t *testing.T) {
	b := newBench(t)
	cli := &cliStop{}
	b.c.runCmd = cli.execute
	cli.code, cli.err = 1, "no such job"
	c := b.c
	c.launchedList["abcdef12"] = &launchedConversation{Job: "abcdef12", Key: "k1"}
	inRegistry(b, 4242, "k1")
	if _, err := c.Terminate(map[string]any{"job": "abcdef12", "sans_session": true}); err == nil {
		t.Fatal("échec de claude stop avalé")
	}
	if c.launchedList["abcdef12"].Terminated {
		t.Error("marquée terminée malgré l'échec")
	}
}

// the `--bg` job no longer exists (daemon restarted) — the conversation only
// lives through the connector's `claude --resume` resumes, and `claude stop`
// fails ("couldn't confirm … was stopped", observed on a real session: five
// failed ends). No live process carries it: the end succeeds anyway, the
// conversation leaves the wake-ups.
func TestTerminateLaunchVanishedJob(t *testing.T) {
	b := newBench(t)
	cli := &cliStop{}
	b.c.runCmd = cli.execute
	cli.code, cli.err = 1, "couldn't confirm ac049fc2 was stopped — the background "+
		"service may be restarting. Try again in a moment."
	c := b.c
	c.launchedList["ac049fc2"] = &launchedConversation{Job: "ac049fc2",
		Key: "ac049fc2-7919-412b-a91a-02330a6e4b3d", Folder: "/d", Binary: "/bin/claude"}
	r, err := c.Terminate(map[string]any{"job": "ac049fc2", "binaire": "/bin/claude",
		"sans_session": true, "session_key": "ac049fc2-7919-412b-a91a-02330a6e4b3d"})
	if err != nil {
		t.Fatalf("fin en échec malgré un job disparu : %v", err)
	}
	if !strings.Contains(r, "removed from connector wake-ups") || !strings.Contains(r, "conversation ac049fc2…") {
		t.Errorf("détail : %q", r)
	}
	if !c.launchedList["ac049fc2"].Terminated {
		t.Error("table : pas marquée terminée")
	}
}

// The key comes from the wake-up table when the action carries none (an end
// served by a server from before this change).
func TestTerminateLaunchVanishedJobTableKey(t *testing.T) {
	b := newBench(t)
	cli := &cliStop{code: 1, err: "no such job"}
	b.c.runCmd = cli.execute
	c := b.c
	c.launchedList["abcdef12"] = &launchedConversation{Job: "abcdef12", Key: "k1"}
	r, err := c.Terminate(map[string]any{"job": "abcdef12", "sans_session": true})
	if err != nil {
		t.Fatalf("fin en échec malgré un job disparu : %v", err)
	}
	if !strings.Contains(r, "k1") || !c.launchedList["abcdef12"].Terminated {
		t.Errorf("détail %q, terminée %v", r, c.launchedList["abcdef12"].Terminated)
	}
}

// Without a process primitive (macOS), no blind recovery: a failure of
// `claude stop` stays a failure, the conversation stays wakeable.
func TestTerminateLaunchVanishedJobWithoutPrimitive(t *testing.T) {
	d := t.TempDir()
	c := &Claude{machine: &startsMachine{notCarried: true},
		root: filepath.Join(d, "claude"), stateDir: filepath.Join(d, "etat"),
		readings: map[string]*reading{}, launchedList: map[string]*launchedConversation{}}
	cli := &cliStop{code: 1, err: "no such job"}
	c.runCmd = cli.execute
	c.launchedList["abcdef12"] = &launchedConversation{Job: "abcdef12", Key: "k1"}
	if _, err := c.Terminate(map[string]any{"job": "abcdef12", "session_key": "k1",
		"sans_session": true}); err == nil {
		t.Fatal("sans primitive, un échec de claude stop reste un échec")
	}
	if c.launchedList["abcdef12"].Terminated {
		t.Error("marquée terminée malgré l'échec")
	}
}

// inRegistry: a registry entry carries this key (live sessions are written
// there, `~/.claude/sessions/<pid>.json` — and their process is alive).
func inRegistry(b *bench, pid int, key string) {
	c := b.c
	if err := os.MkdirAll(filepath.Join(c.root, "sessions"), 0o700); err != nil {
		b.t.Fatal(err)
	}
	bytesList, _ := json.Marshal(map[string]any{"pid": pid, "sessionId": key, "kind": "interactive"})
	if err := os.WriteFile(filepath.Join(c.root, "sessions", strconv.Itoa(pid)+".json"),
		bytesList, 0o600); err != nil {
		b.t.Fatal(err)
	}
	b.m.put(pid, true)
}

func isRefusal(err error) bool {
	var r *contract.Refusal
	return errors.As(err, &r)
}
