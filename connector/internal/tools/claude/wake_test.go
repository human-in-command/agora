package claude

// The wake-up of a dead conversation, without process or registry (machine and
// start simulated, temporary directories, real Unix socket for the live
// channel) — template of zcode/launch_test.go.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

type simulatedMachine struct {
	contract.Machine
	mu       sync.Mutex
	liveOnes map[int]bool
}

func (m *simulatedMachine) Name() string { return "linux" }

func (m *simulatedMachine) ProcessAlive(pid int, _ string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.liveOnes[pid], nil
}
func (m *simulatedMachine) ProcessStart(int) (string, error) { return "1", nil }

// SystemErrorName: nothing (Deliver outside the table quotes the socket error).
func (m *simulatedMachine) SystemErrorName(uintptr) string { return "" }

func (m *simulatedMachine) put(pid int, v bool) {
	m.mu.Lock()
	m.liveOnes[pid] = v
	m.mu.Unlock()
}

type simulatedTurn struct {
	cmd    []string
	env    []string
	output string
	pid    int
	folder string
}

type bench struct {
	t         *testing.T
	c         *Claude
	m         *simulatedMachine
	mu        sync.Mutex
	turns     []simulatedTurn
	journaled []string
}

func newBench(t *testing.T) *bench {
	d := t.TempDir()
	m := &simulatedMachine{liveOnes: map[int]bool{}}
	b := &bench{t: t, m: m}
	c := &Claude{machine: m, root: filepath.Join(d, "claude"), stateDir: filepath.Join(d, "etat"),
		readings: map[string]*reading{}, launchedList: map[string]*launchedConversation{}}
	c.start = func(cmd []string, folder string, env []string, output, _ string) (int, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		pid := 1000 + len(b.turns)
		b.turns = append(b.turns, simulatedTurn{cmd, env, output, pid, folder})
		m.put(pid, true)
		return pid, nil
	}
	c.Journal = func(x string) {
		b.mu.Lock()
		b.journaled = append(b.journaled, x)
		b.mu.Unlock()
	}
	b.c = c
	t.Cleanup(c.stopWatches)
	return b
}

func (b *bench) last() simulatedTurn {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.turns[len(b.turns)-1]
}

func (b *bench) turnCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.turns)
}

// finish: the resume turn ends, successfully or not.
func (b *bench) finish(t simulatedTurn, succeeded bool) {
	body := `{"type":"result","subtype":"success","result":"OK"}`
	if !succeeded {
		body = `{"type":"result","subtype":"error_during_execution"}`
	}
	if err := os.WriteFile(t.output, []byte(body), 0o600); err != nil {
		b.t.Fatal(err)
	}
	b.m.put(t.pid, false)
}

func (b *bench) delivery(key, socket string) *claudeDelivery {
	return &claudeDelivery{tool: b.c, key: key, socket: socket, stop: make(chan struct{})}
}

// known: a conversation the connector spawned (table).
func (b *bench) known(job, key, folder string) {
	b.c.recordLaunched(job, key, contract.Launch{Folder: folder, Permission: "bypassPermissions",
		Role: "roleur"}, "/x/claude")
}

func account(d string) int { return len(files(d)) }

func TestPureCommands(t *testing.T) {
	c := ResumeCommand("/x/claude", "cse_1", "msg", "acceptEdits")
	if strings.Join(c, " ") != "/x/claude --resume cse_1 -p msg --permission-mode acceptEdits --output-format json" {
		t.Errorf("reprise : %q", c)
	}
	d := t.TempDir()
	f1 := filepath.Join(d, "0001-agora-a.json")
	f2 := filepath.Join(d, "0002-agora-b.json")
	os.WriteFile(f1, []byte(`{"content": "premier"}`), 0o600)
	os.WriteFile(f2, []byte(`{"content": "second"}`), 0o600)
	text, taken := ResumeText([]string{f1, f2}) // in name order
	if len(taken) != 2 || strings.Index(text, "premier") > strings.Index(text, "second") {
		t.Errorf("regroupement : %q %v", text, taken)
	}
	big := filepath.Join(d, "0000-agora-g.json")
	os.WriteFile(big, []byte(`{"content": "`+strings.Repeat("x", promptMax+10)+`"}`), 0o600)
	if _, taken := ResumeText([]string{big, f1}); len(taken) != 1 {
		t.Errorf("promptMax : %d retenus", len(taken))
	}
	if !TurnSucceeded([]byte("en-tête\n{\"type\": \"result\", \"subtype\": \"success\"}")) {
		t.Error("un tour réussi")
	}
	if TurnSucceeded([]byte(`{"type": "result", "subtype": "error_during_execution"}`)) || TurnSucceeded(nil) {
		t.Error("un tour en échec ou muet n'est pas réussi")
	}
}

// (e) a conversation outside the table (opened on the desktop, driven remotely
// without the connector): never touched.
func TestConversationOutsideTable(t *testing.T) {
	b := newBench(t)
	l := b.delivery("cse_bureau", filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("message", map[string]any{"id": 1}); err == nil {
		t.Error("un message hors table est pris en charge")
	}
	b.c.drive(l)
	if b.turnCount() != 0 || b.c.WokenByConnector("cse_bureau") {
		t.Errorf("conversation hors table touchée : %d tours", b.turnCount())
	}
	if v, why, end := l.Pulse(); v || end || !strings.Contains(why, "disparue") {
		t.Errorf("pouls hors table : %v %q %v", v, why, end)
	}
}

// The polling of a known conversation: dead, it stays served (wakeable); ended,
// the end is already decided.
func TestPulseKnownConversation(t *testing.T) {
	b := newBench(t)
	key := "cse_03PoUlS"
	b.known("job1", key, t.TempDir())
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	v, why, end := l.Pulse()
	if !v || end || !strings.Contains(why, "claude --resume") {
		t.Errorf("pouls réveillable : %v %q %v", v, why, end)
	}
	b.c.terminateConversation("job1")
	if v, _, end := l.Pulse(); v || !end {
		t.Errorf("pouls terminée : %v %v", v, end)
	}
}

// Re-linking (Refresh / hook shim demarrer) brings a conversation into a
// table; LocalSessionIn resolves it dead, the "process not found" refusal
// stays for the others.
func TestLinkAndResolve(t *testing.T) {
	b := newBench(t)
	key := "cse_04ReLiE"
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	l.Refresh(contract.Signal{Cwd: "/tmp/mondepot", Mode: "bypass", Role: "lecteur", PID: 55, WithPID: true,
		Socket: filepath.Join(t.TempDir(), "autre.sock")})
	if !b.c.WokenByConnector(key) {
		t.Fatal("conversation reliée inconnue de la table")
	}
	s, no := b.c.LocalSession(contract.SessionRef{SessionKey: key})
	if no != nil || s.Folder != "/tmp/mondepot" {
		t.Fatalf("session résolue : %+v %v", s, no)
	}
	if _, no := b.c.LocalSession(contract.SessionRef{SessionKey: "cse_hors_table"}); no == nil ||
		!strings.Contains(no.Reason, "process not found") {
		t.Errorf("refus d'une conversation inconnue : %v", no)
	}
}

// (f) an ended conversation is forgotten after 7 days; a recent one stays.
func TestForgottenAfterSevenDays(t *testing.T) {
	b := newBench(t)
	b.known("job1", "cse_vieille", t.TempDir())
	b.c.terminateConversation("job1")
	b.known("job2", "cse_recente", t.TempDir())
	// the ended one is more than 7 days old (forgetting is judged at loading)
	b.c.lmu.Lock()
	b.c.byKey("cse_vieille").LaunchedAt = float64(time.Now().Add(-8 * 24 * time.Hour).Unix())
	b.c.persist()
	b.c.lmu.Unlock()
	c2 := &Claude{stateDir: b.c.stateDir}
	c2.loadLaunched()
	if c2.byKey("cse_vieille") != nil {
		t.Error("conversation terminée vieille non oubliée")
	}
	if c2.byKey("cse_recente") == nil {
		t.Error("conversation récente oubliée")
	}
}

func TestWakeFailureBackoff(t *testing.T) {
	wantSeq := []struct {
		failures int
		want     time.Duration
	}{
		{0, 30 * time.Second},
		{1, 30 * time.Second},
		{2, time.Minute},
		{3, 2 * time.Minute},
		{4, 4 * time.Minute},
		{5, 8 * time.Minute},
		{6, 10 * time.Minute},
		{7, 10 * time.Minute},
		{20, 10 * time.Minute},
	}
	for _, tc := range wantSeq {
		if got := nextFailurePause(tc.failures); got != tc.want {
			t.Errorf("nextFailurePause(%d) = %s, want %s", tc.failures, got, tc.want)
		}
	}

	b := newBench(t)
	key := "cse_backoff"
	b.known("job1", key, t.TempDir())
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("msg 1", map[string]any{"id": 1}); err != nil {
		t.Fatal(err)
	}
	expected := []time.Duration{
		30 * time.Second,
		time.Minute,
		2 * time.Minute,
		4 * time.Minute,
		8 * time.Minute,
		10 * time.Minute,
		10 * time.Minute,
	}
	for i, want := range expected {
		b.c.drive(l)
		b.finish(b.last(), false)
		b.c.drive(l)
		b.c.lmu.Lock()
		r := b.c.byKey(key)
		d := time.Until(r.nextTry)
		r.nextTry = time.Time{}
		b.c.lmu.Unlock()
		if d < want-2*time.Second || d > want+2*time.Second {
			t.Fatalf("failure %d: pause %s, want ~%s", i+1, d, want)
		}
	}

	// A successful wake resets the backoff to the first step (30s).
	b.c.drive(l)
	b.finish(b.last(), true)
	b.c.drive(l)
	b.c.lmu.Lock()
	wf := b.c.byKey(key).wakeFailures
	b.c.lmu.Unlock()
	if wf != 0 {
		t.Fatalf("after success: wakeFailures = %d, want 0", wf)
	}
	if err := l.Deliver("msg 2", map[string]any{"id": 2}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	b.finish(b.last(), false)
	b.c.drive(l)
	b.c.lmu.Lock()
	d := time.Until(b.c.byKey(key).nextTry)
	b.c.lmu.Unlock()
	if d < 28*time.Second || d > 32*time.Second {
		t.Fatalf("first failure after success: pause %s, want ~30s", d)
	}
}

func TestResumeTurnReportsExhaustedPlan(t *testing.T) {
	b := newBench(t)
	key := "cse_plan"
	b.known("job1", key, t.TempDir())

	var calls int
	var gotProvider, gotWindow, gotDetail string
	b.c.OnPlanExhausted(func(provider, window string, _ time.Time, detail string) {
		calls++
		gotProvider, gotWindow, gotDetail = provider, window, detail
	})
	var turnFailures int
	b.c.OnTurn(func(r contract.TurnResult) {
		if r.Cause != "" {
			turnFailures++
		}
	})

	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("msg 1", map[string]any{"id": 10}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	turn := b.last()
	body := `{"type":"result","subtype":"error_during_execution","result":"You've hit your limit · resets 2pm"}`
	if err := os.WriteFile(turn.output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	b.m.put(turn.pid, false)
	b.c.drive(l)
	if calls != 1 || gotProvider != "anthropic" || gotWindow != "5h" || !strings.Contains(strings.ToLower(gotDetail), "hit your limit") {
		t.Fatalf("OnPlanExhausted: calls=%d provider=%q window=%q detail=%q", calls, gotProvider, gotWindow, gotDetail)
	}
	if turnFailures != 0 {
		t.Fatalf("quota refusal should not report a turn failure, got %d", turnFailures)
	}

	// Non-quota failure: does not trigger OnPlanExhausted, reports TurnFailed.
	b.c.lmu.Lock()
	b.c.byKey(key).nextTry = time.Time{}
	b.c.lmu.Unlock()
	b.c.drive(l)
	turn = b.last()
	if err := os.WriteFile(turn.output, []byte(`{"type":"result","subtype":"error_during_execution","result":"generic error"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b.m.put(turn.pid, false)
	b.c.drive(l)
	if calls != 1 {
		t.Fatalf("non-quota failure triggered OnPlanExhausted: calls=%d", calls)
	}
	if turnFailures != 1 {
		t.Fatalf("non-quota failure should report TurnFailed once, got %d", turnFailures)
	}
}
