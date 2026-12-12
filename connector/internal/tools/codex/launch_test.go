package codex

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// movedClock: the clock of readyDaemon in tests. It runs like the real one; the
// test also moves it forward without waiting.
type movedClock struct{ at, real time.Time }

func newMovedClock() *movedClock {
	now := time.Now()
	return &movedClock{at: now, real: now}
}

// Now: the clock of readyDaemon.
func (k *movedClock) Now() time.Time { return k.at.Add(time.Since(k.real)) }

// Skip: moves the clock forward by `d`.
func (k *movedClock) Skip(d time.Duration) { k.at = k.at.Add(d) }

// socketFile: the daemon's socket, as a plain file (the client only checks that
// it is there).
func socketFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// heldClient: the adapter's client over held timers — its loop never tries again
// by itself — in place of the one `Daemon()` would build and start.
func heldClient(t *testing.T, c *Codex, compose func() (net.Conn, error)) (*Daemon, *heldTimers) {
	t.Helper()
	held := newHeldTimers()
	d := NewDaemon(DaemonSocket(c.home), nil)
	d.timer, d.compose = held.timer, compose
	d.Start()
	c.dmu.Lock()
	c.daemon = d
	c.dmu.Unlock()
	return d, held
}

// joinedComplete: the client is joined, with all the methods delivery needs.
func joinedComplete(t *testing.T, d *Daemon) {
	t.Helper()
	if ready, complete, reason := d.State(); !ready || !complete {
		t.Fatalf("daemon not joined: ready=%v complete=%v (%s)", ready, complete, reason)
	}
}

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

// The daemon hands its environment to every session it carries: nothing of a
// session reaches it (the connector's own identity, a role, a repository, a
// pause, the identity variable of a tool), the rest of the environment does,
// and CODEX_HOME is that of the adapter, alone.
func TestDaemonEnv(t *testing.T) {
	kept := []string{"PATH=/usr/bin:/bin", "HOME=/home/u", "HTTPS_PROXY=http://proxy.example:3128", "LANG=C.UTF-8"}
	for name, inherited := range map[string][]string{
		"session variables, another CODEX_HOME": {
			"AGORA_SESSION_ID=7", "AGORA_SESSION_CODE=ralab", "AGORA_ROLE=relecteur", "AGORA_REPO=perso/agora",
			"AGORA_OFF=1", ThreadVariable + "=" + trialThread, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=cle-61",
			"CLAUDE_ENV_FILE=/tmp/claude-env", "ZCODE_SESSION_ID=sess_abc", "ZCODE_PROJECT_DIR=/work/x",
			"CODEX_HOME=/home/u/.codex-elsewhere",
		},
		"nothing to discard": nil,
	} {
		want := append(slices.Clone(kept), "CODEX_HOME=/home/u/.codex")
		if got := daemonEnv(append(slices.Clone(kept), inherited...), "/home/u/.codex"); !slices.Equal(got, want) {
			t.Errorf("%s: environment of the daemon:\n got  %v\n want %v", name, got, want)
		}
	}
}

// The daemon refuses a spawn because it does not accept the login it runs
// with: the refusal says what the machine owner has to do, without repeating
// the daemon's text. Any other refusal keeps that text, and a daemon that
// cannot be reached is a failure.
func TestLaunchErrorOnRefusedLogin(t *testing.T) {
	for name, answer := range map[string]string{
		"status and word":      "401 Unauthorized",
		"status with a reason": "request failed with status code 401: token expired",
		"word alone":           "Unauthorized",
		"lower case":           "unauthorized: no credentials",
	} {
		var r *contract.Refusal
		err := launchError(TurnStartMethod, &RPCError{Message: answer + " (detail-of-the-account)"})
		if !errors.As(err, &r) {
			t.Fatalf("%s: want a refusal, got %v", name, err)
		}
		if want := "Codex refused " + TurnStartMethod + ": 401 Unauthorized. "; !strings.HasPrefix(r.Reason, want) {
			t.Errorf("%s: %q", name, r.Reason)
		}
		for _, action := range []string{"`codex login`", "`codex app-server daemon restart`"} {
			if !strings.Contains(r.Reason, action) {
				t.Errorf("%s: %q does not say %s", name, r.Reason, action)
			}
		}
		if strings.Contains(r.Reason, "detail-of-the-account") {
			t.Errorf("%s: the refusal repeats the daemon's text: %q", name, r.Reason)
		}
	}
	for name, answer := range map[string]string{
		"another status":   "400 Bad Request: unknown model",
		"digits in an id":  "thread 0199c1d2-7c30-7a41-9f0e-2f4a6b8c0401 not found",
		"method not found": "unknown variant `agora/sonde-des-methodes`",
	} {
		var r *contract.Refusal
		err := launchError(ThreadStartMethod, &RPCError{Message: answer})
		if want := "Codex refused " + ThreadStartMethod + ": " + answer; !errors.As(err, &r) || r.Reason != want {
			t.Errorf("%s: got %v, want a refusal %q", name, err, want)
		}
	}
	var f *contract.Failure
	if err := launchError(ThreadStartMethod, ErrDaemonMissing); !errors.As(err, &f) {
		t.Errorf("daemon unreachable: want a failure, got %v", err)
	}
}

// The text of a refused login goes to the machine log, and only there; the
// text of any other refusal goes to Agora, and is not logged.
func TestSpawnRefusedKeepsLoginTextInMachineLog(t *testing.T) {
	c := trialCodex(t, nil)
	var lines []string
	c.journal = func(l string) { lines = append(lines, l) }

	var r *contract.Refusal
	err := c.spawnRefused(TurnStartMethod, &RPCError{Message: "401 Unauthorized: detail-of-the-account"})
	if !errors.As(err, &r) || strings.Contains(r.Reason, "detail-of-the-account") || len(lines) != 1 ||
		!strings.Contains(lines[0], "detail-of-the-account") || !strings.Contains(lines[0], TurnStartMethod) {
		t.Fatalf("refused login — refusal: %v\nmachine log: %q", err, lines)
	}
	err = c.spawnRefused(ThreadStartMethod, &RPCError{Message: "400 Bad Request: detail-of-the-request"})
	if !errors.As(err, &r) || !strings.Contains(r.Reason, "detail-of-the-request") || len(lines) != 1 {
		t.Fatalf("other refusal — refusal: %v\nmachine log: %q", err, lines)
	}
}

// `daemon start` returns long after the spawn asked for the daemon (a cold start
// unpacks the managed daemon first): the delay to be joined runs from its
// return, so the start eats none of it.
func TestReadyDaemonWaitRunsFromDaemonStart(t *testing.T) {
	c := trialCodex(t, nil)
	c.home = t.TempDir() // no socket there: the daemon has to be started
	k := newMovedClock()
	c.now = k.Now
	c.startDaemon = func() error { k.Skip(time.Hour); return nil }
	polls := 0
	c.pause = func(wait time.Duration) { polls++; k.Skip(wait) } // the daemon never joins
	_, err := c.readyDaemon()
	var r *contract.Refusal
	if !errors.As(err, &r) || polls < int(joinWait/pollEvery) {
		t.Fatalf("err=%v after %d looks: the delay to be joined was not granted once `daemon start` returned", err, polls)
	}
}

// The same cold start, and the daemon joins right after it: the spawn gets its
// daemon instead of a refusal on a deadline that expired during the start.
func TestReadyDaemonJoinsAfterSlowDaemonStart(t *testing.T) {
	c := trialCodex(t, nil)
	c.home = t.TempDir() // no socket there: the daemon has to be started
	d := c.Daemon()
	k := newMovedClock()
	c.now = k.Now
	c.startDaemon = func() error { k.Skip(time.Hour); return nil }
	c.pause = func(time.Duration) {
		d.mu.Lock()
		d.ready = true // joined during the first look after `daemon start`
		d.mu.Unlock()
	}
	got, err := c.readyDaemon()
	if err != nil || got != d {
		t.Fatalf("err=%v", err)
	}
}

// Cold start, end to end: the client gave up on the missing socket and is held
// in its backoff; `daemon start` returns long after the spawn arrived, with the
// socket. The whole delay is granted from there, and the client is woken.
func TestReadyDaemonJoinsAfterColdStart(t *testing.T) {
	c := trialCodex(t, nil)
	k := newMovedClock()
	c.now = k.Now
	fake := fakeDaemon(t)
	d, held := heldClient(t, c, fake)
	held.next(t) // socket missing: the client failed once and is held in its backoff
	joined := onJoined(d)
	c.pause = func(time.Duration) { await(t, joined) } // a look lasts until the client is joined
	c.startDaemon = func() error {
		k.Skip(time.Hour)
		socketFile(t, d.socket)
		return nil
	}
	got, err := c.readyDaemon()
	if err != nil || got != d {
		t.Fatalf("err=%v", err)
	}
	joinedComplete(t, d)
}

// The daemon was started by someone else and refused the client's first try:
// its socket is there, so readyDaemon wakes the client instead of letting its
// backoff run, and does not ask to start the daemon.
func TestReadyDaemonWakesClientHeldInBackoff(t *testing.T) {
	c := trialCodex(t, nil)
	c.startDaemon = func() error {
		t.Error("the daemon's socket is there: `daemon start` must not be asked")
		return errors.New("no daemon to start in this test")
	}
	socketFile(t, DaemonSocket(c.home))
	fake := fakeDaemon(t)
	tries := 0
	d, held := heldClient(t, c, func() (net.Conn, error) {
		tries++
		if tries == 1 {
			return nil, errors.New("refused") // the daemon was still starting
		}
		return fake()
	})
	held.next(t) // refused: the client is held in its backoff
	joined := onJoined(d)
	c.pause = func(time.Duration) { await(t, joined) } // a look lasts until the client is joined
	got, err := c.readyDaemon()
	if err != nil || got != d {
		t.Fatalf("err=%v", err)
	}
	joinedComplete(t, d)
}
