package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
)

// The capabilities the adapter must hold (first three work items).
var (
	_ contract.Tool                       = (*Codex)(nil)
	_ contract.Delivers                   = (*Codex)(nil)
	_ contract.ReadsTurnState             = (*Codex)(nil)
	_ contract.ReadsActivity              = (*Codex)(nil)
	_ contract.ReadsModel                 = (*Codex)(nil)
	_ contract.ReadsTokens                = (*Codex)(nil)
	_ contract.ModelCatalog               = (*Codex)(nil)
	_ contract.ModelsRefresher            = (*Codex)(nil)
	_ contract.Shim                       = (*Codex)(nil)
	_ contract.Hooks                      = (*Codex)(nil)
	_ contract.Joins                      = (*Codex)(nil)
	_ contract.CustomWelcome              = (*Codex)(nil)
	_ contract.IdentificationHints        = (*Codex)(nil)
	_ contract.MultipleSessionsPerProcess = (*Codex)(nil)
	_ contract.ChecksProcess              = (*Codex)(nil)
	_ contract.PartialWakeup              = (*Codex)(nil)
	_ contract.DeliveryProperties         = (*Codex)(nil)
	_ contract.ToolGaps                   = (*Codex)(nil)
	_ contract.WelcomeCap                 = (*Codex)(nil)
	_ contract.ExecutableName             = (*Codex)(nil)
	_ contract.Delivery                   = (*codexDelivery)(nil)
)

const trialThread = "01a1cf93-dcf7-7912-a67b-fbf35430e270" // that of the bench (testdata)

// -- fake machine and service ----------------------------------------------------

type trialLock struct{ released *bool }

func (v trialLock) Release() error { *v.released = true; return nil }

type trialMachine struct {
	contract.Machine
	argv    map[int][]string
	parents map[int]int
	held    map[string]bool
}

func (m *trialMachine) Name() string    { return "linux" }
func (m *trialMachine) LogHint() string { return "journal de l'essai" }
func (m *trialMachine) CommandLine(pid int) ([]string, error) {
	if a, ok := m.argv[pid]; ok {
		return a, nil
	}
	return nil, os.ErrNotExist
}
func (m *trialMachine) Parent(pid int) (int, error) {
	if p, ok := m.parents[pid]; ok {
		return p, nil
	}
	return 0, os.ErrNotExist
}
func (m *trialMachine) Lock(path string) (contract.Lock, error) {
	if m.held == nil {
		m.held = map[string]bool{}
	}
	if m.held[path] {
		return nil, nil
	}
	m.held[path] = true
	l := false
	return trialLock{&l}, nil
}

type trialService struct {
	signals      []contract.Signal
	response     map[string]any
	journal      []string
	unsubscribed bool
}

func (s *trialService) Send(command string, sig contract.Signal, _ time.Duration, _ bool) map[string]any {
	s.signals = append(s.signals, sig)
	return s.response
}
func (s *trialService) Unsubscribed(string) bool { return s.unsubscribed }
func (s *trialService) Log(l string)             { s.journal = append(s.journal, l) }

// trialCodex: an adapter whose CODEX_HOME and state are throwaway directories;
// the daemon socket is that of this CODEX_HOME.
func trialCodex(t *testing.T, m contract.Machine) *Codex {
	t.Helper()
	d := shortFolder(t)
	if m == nil {
		m = &trialMachine{}
	}
	c := New(m, pyjson.O("home", filepath.Join(d, "h")), nil)
	c.mailboxes = filepath.Join(d, "e")
	t.Cleanup(func() {
		if dm := c.daemonIfStarted(); dm != nil {
			dm.Stop()
		}
	})
	return c
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// -- protocol --------------------------------------------------------------------

// The probe of the real daemon lists all its methods, including those of
// delivery; an error of another shape allows no conclusion.
func TestRealDaemonProbe(t *testing.T) {
	m := ProbeMethods(realProbe(t))
	if len(m) < 150 {
		t.Fatalf("%d méthodes lues dans la sonde réelle", len(m))
	}
	if l := MissingOnes(m); len(l) != 0 {
		t.Fatalf("méthodes manquantes au démon 0.167.2 : %v", l)
	}
	if ProbeMethods(&RPCError{Message: "method not found"}) != nil {
		t.Fatal("une erreur sans liste ne dit rien")
	}
	delete(m, SteerMethod)
	if l := MissingOnes(m); len(l) != 1 || l[0] != SteerMethod {
		t.Fatalf("manquantes : %v", l)
	}
}

// The scenario recorded on the real daemon, replayed: the status cache follows
// the notifications (idle → active → idle, four turns).
func TestReplayOfRealScenario(t *testing.T) {
	d := NewDaemon("/nulle-part", nil)
	var tail []string
	for _, l := range bytes.Split(readFixture(t, "demon-0.167.2.jsonl"), []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var e struct {
			Dir string          `json:"dir"`
			M   json.RawMessage `json:"m"`
		}
		if err := json.Unmarshal(l, &e); err != nil {
			t.Fatal(err)
		}
		if e.Dir != "in" {
			continue
		}
		var m Message
		if err := json.Unmarshal(e.M, &m); err != nil {
			t.Fatal(err)
		}
		if m.ID != nil {
			continue // responses are not awaited here
		}
		d.receive(m)
		if m.Method == "thread/status/changed" {
			st, _, _ := d.KnownStatus(trialThread)
			tail = append(tail, st.Type)
		}
	}
	if got := strings.Join(tail, ","); got != "active,idle,active,idle,active,idle,active,idle,active,idle" {
		t.Fatalf("suite des statuts : %s", got)
	}
}

func TestVersionAndProcess(t *testing.T) {
	if v := VersionOf("codex-cli 0.167.2\n"); v != "0.167.2" {
		t.Fatalf("version %q", v)
	}
	if v := VersionOf("rien de lisible"); v != "" {
		t.Fatalf("version %q", v)
	}
	for _, a := range [][]string{
		{"/x/releases/0.167.2-x86_64-unknown-linux-musl/bin/codex", "app-server", "--listen", "unix://", "--managed-daemon"},
		{`C:\npm\codex.exe`, "--no-daemon"},
	} {
		if !IsCodex(a) {
			t.Errorf("%v : un Codex", a)
		}
	}
	for _, a := range [][]string{{"node", "/x/codex.js"}, {"/usr/bin/claude"}, nil} {
		if IsCodex(a) {
			t.Errorf("%v : pas un Codex", a)
		}
	}
	c := New(&trialMachine{}, nil, nil)
	if v := c.IdentificationVariables(); len(v) != 1 || v[0] != "CODEX_THREAD_ID" {
		t.Fatalf("variables : %v", v)
	}
	if !c.MultipleSessionsPerProcess() {
		t.Fatal("le démon porte plusieurs sessions")
	}
}

// -- the daemon ------------------------------------------------------------------

// Alone, the loop waits twice as long after each failure, up to maxWait. A wake
// cuts the longest of these waits, and the backoff starts over: a daemon back
// after a long absence is joined at once, not at the end of the backoff.
func TestWakeCutsTheBackoff(t *testing.T) {
	sock := filepath.Join(shortFolder(t), "control.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil { // the socket is there: any file does
		t.Fatal(err)
	}
	d := NewDaemon(sock, nil)
	held := newHeldTimers()
	d.timer = held.timer
	var up atomic.Bool // the daemon refuses until it is up
	fake := fakeDaemon(t)
	d.compose = func() (net.Conn, error) {
		if !up.Load() {
			return nil, errors.New("refused")
		}
		return fake()
	}
	d.Start()
	t.Cleanup(d.Stop)

	for _, want := range []time.Duration{minWait, 2 * minWait, 4 * minWait, 8 * minWait, 16 * minWait, maxWait, maxWait} {
		tm := held.next(t)
		if tm.wait != want {
			t.Fatalf("wait asked: %s, want %s", tm.wait, want)
		}
		tm.elapse()
	}
	long := held.next(t) // the loop is held for maxWait
	if long.wait != maxWait {
		t.Fatalf("wait asked: %s, want %s", long.wait, maxWait)
	}
	d.Wake()
	// The try comes at once; the daemon still refuses: the backoff starts over.
	again := held.next(t)
	if again.wait != minWait || !long.givenUp() {
		t.Fatalf("after a wake: wait asked %s (want %s), long wait given up: %v", again.wait, minWait, long.givenUp())
	}
	up.Store(true)
	joined := onJoined(d)
	d.Wake()
	await(t, joined)
}

// Wake never blocks, and calls closer together than one try count for one:
// three calls before the loop runs cut one wait only; the next one runs its
// course and the backoff doubles.
func TestWakeCountsForOne(t *testing.T) {
	d := NewDaemon(filepath.Join(shortFolder(t), "absent.sock"), nil) // nothing to connect to
	held := newHeldTimers()
	d.timer = held.timer
	for range 3 {
		d.Wake()
	}
	d.Start()
	t.Cleanup(d.Stop)
	first := held.next(t)
	second := held.next(t) // the one token cut the first wait: the loop asked again
	if first.wait != minWait || second.wait != minWait || !first.givenUp() {
		t.Fatalf("waits asked: %s then %s, first given up: %v", first.wait, second.wait, first.givenUp())
	}
	// Had the other two calls been kept, they would have cut the second wait
	// too, and the backoff would have started over instead of doubling.
	second.elapse()
	if third := held.next(t); third.wait != 2*minWait {
		t.Fatalf("wait asked: %s, want %s", third.wait, 2*minWait)
	}
}

// AwaitReady wakes the client first: one held in its backoff by a daemon that
// was still starting is joined now, not at the end of its wait.
func TestAwaitReadyWakesClientHeldInBackoff(t *testing.T) {
	sock := filepath.Join(shortFolder(t), "control.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil { // the socket is there: any file does
		t.Fatal(err)
	}
	d := NewDaemon(sock, nil)
	held := newHeldTimers()
	d.timer = held.timer
	fake := fakeDaemon(t)
	tries := 0
	d.compose = func() (net.Conn, error) {
		tries++
		if tries == 1 {
			return nil, errors.New("refused") // the daemon was still starting
		}
		return fake()
	}
	d.Start()
	t.Cleanup(d.Stop)
	held.next(t) // refused: the client is held in its backoff
	if !d.AwaitReady(2 * time.Second) {
		t.Fatal("daemon not joined: the client stayed in its backoff")
	}
}

// -- delivery --------------------------------------------------------------------

// Daemon absent: the letter goes into the box; the Stop hook collects it once
// (decision: block), never twice in a row.
func TestTurnEndFallback(t *testing.T) {
	c := trialCodex(t, nil)
	s := &contract.LocalSession{Tool: Tool, Key: trialThread}
	liv, err := c.OpenDelivery(s, contract.Signal{SessionID: 7, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()
	if err := liv.Deliver("Message 55 de quelqu'un", map[string]any{"id": 55}); err != nil {
		t.Fatal(err)
	}
	if err := liv.Deliver("Message 55 de quelqu'un", map[string]any{"id": 55}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(liv.Detail(), "turn end") {
		t.Fatalf("detail: %q", liv.Detail())
	}
	svc := &trialService{}
	var output bytes.Buffer
	c.Run("stop", readFixture(t, "hook-stop.json"), nil, svc, &output, &bytes.Buffer{})
	var r map[string]any
	if err := json.Unmarshal(output.Bytes(), &r); err != nil {
		t.Fatalf("sortie du Stop : %q", output.String())
	}
	if r["decision"] != "block" || strings.Count(r["reason"].(string), "Message 55") != 1 {
		t.Fatalf("Stop : %v", r)
	}
	output.Reset()
	c.Run("stop", readFixture(t, "hook-stop.json"), nil, svc, &output, &bytes.Buffer{})
	if strings.TrimSpace(output.String()) != "{}" {
		t.Fatalf("Stop sans lettre : %q", output.String())
	}
	// stop_hook_active: never a chained restart
	_ = depositLetter(mailboxOf(c.mailboxes, trialThread), "agora-56", "x")
	output.Reset()
	c.Run("stop", []byte(`{"session_id":"`+trialThread+`","stop_hook_active":true}`), nil, svc, &output, &bytes.Buffer{})
	if strings.TrimSpace(output.String()) != "{}" {
		t.Fatalf("Stop déjà relancé : %q", output.String())
	}
}

// -- the hook shim ---------------------------------------------------------------

// Without a daemon: activity and turn are unknown.
func TestActivityWithoutDaemon(t *testing.T) {
	c := trialCodex(t, nil)
	s := &contract.LocalSession{Tool: Tool, Key: trialThread}
	if a, known, _ := c.ReadActivity(s); known || a.State != contract.ActivityUnknown {
		t.Fatalf("activité sans démon : %+v", a)
	}
	if _, known, _ := c.ReadTurnState(s); known {
		t.Fatal("tour connu sans démon")
	}
}

// -- hooks and trust -------------------------------------------------------------

// Our hooks merged into the user's hooks.json, never the rest; removal only
// takes them out.
func TestMergedHooks(t *testing.T) {
	d := t.TempDir()
	f := CodexFile(d)
	user := `{"description":"à moi","hooks":{"Stop":[{"hooks":[{"type":"command","command":"/home/u/mon-hook.sh"}]}]}}`
	if err := os.WriteFile(f.Path, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := t.TempDir()
	if _, err := f.InstallHooks(CodexHooks("/home/u/.agora/bin/agora"), saved); err != nil {
		t.Fatal(err)
	}
	if l := f.VerifyHooks(CodexHooks("/home/u/.agora/bin/agora")); l != "" {
		t.Fatalf("après pose : %s", l)
	}
	b, _ := os.ReadFile(f.Path)
	s := string(b)
	for _, x := range []string{"/home/u/mon-hook.sh", `"à moi"`, "shim codex start", "shim codex stop", "shim codex end",
		"shim codex permission", `"additionalContextLimit": 5000`, `"timeout": 3`} {
		if !strings.Contains(s, x) {
			t.Errorf("%s absent de %s", x, s)
		}
	}
	if e, _ := os.ReadDir(saved); len(e) == 0 {
		t.Error("pas de sauvegarde")
	}
	if _, err := f.InstallHooks(nil, saved); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(f.Path)
	if strings.Contains(string(b), "cale codex") || !strings.Contains(string(b), "/home/u/mon-hook.sh") {
		t.Fatalf("après retrait : %s", b)
	}
	for _, h := range CodexHooks("/home/u/.agora/bin/agora") {
		if !hooks.IsOurs(h.Command) {
			t.Errorf("%s : pas reconnu comme nôtre", h.Command)
		}
	}
}

// Verify is read-only (`agora etat` calls it on all tools): it does not start
// the daemon client; Join does.
func TestVerifyDoesNotStartDaemon(t *testing.T) {
	t.Setenv("HOME", shortFolder(t))
	c := trialCodex(t, nil)
	if _, err := c.Verify(); err != nil {
		t.Fatal(err)
	}
	if c.daemonIfStarted() != nil {
		t.Fatal("Verifier a lancé le client du démon")
	}
	c.Join()
	if c.daemonIfStarted() == nil {
		t.Fatal("Rejoindre n'a pas lancé le client du démon")
	}
}
