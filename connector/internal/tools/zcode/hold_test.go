package zcode

// Tests of the holding: FAKE engine — the real one is played on the test bench
// (TestMoteurReel covers the push and the protocol client). A failure keeps the
// conversation on the holding — never a switch to another mode, the message waits in
// the box.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
)

// fakeEngine: answers everything, emits the end of turn on send, counts everything.
type fakeEngine struct {
	mu             sync.Mutex
	calls          []string
	closed         bool
	sends          []string
	params         map[string][]map[string]any // the received parameters, per method
	events         chan Event
	sendFailure    bool
	busy           int            // the next n session/send are refused "prompt already running"
	turnFailure    string         // non-empty: the turn ends in turn.failed, with this cause as payload
	failurePayload map[string]any // non nil: the exact payload of turn.failed (the "retryable")
	stderr         string         // the engine's standard error (LastError)
	retain         chan struct{}  // non nil: the end of a successful turn waits until it is closed (turn in flight)
	key            string         // non-empty: the identifier returned by session/create (otherwise the directory)
	settings       map[string]any // the settings returned by session/create (nil: none)
	// session/setThoughtLevel fails (the engine refuses the level for the served model).
	setLevelFailure bool
	// non nil: the exact payload of a successful turn.completed (nil: empty payload).
	completedPayload map[string]any
}

func newFakeEngine() *fakeEngine {
	f := &fakeEngine{events: make(chan Event, 16)}
	return f
}

func (f *fakeEngine) Call(_ context.Context, method string, params map[string]any) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)
	if f.params == nil {
		f.params = map[string][]map[string]any{}
	}
	f.params[method] = append(f.params[method], params)
	switch method {
	case "session/resume", "session/subscribe", "session/close", "session/setMode",
		"provider/updateAccountConfig":
		return map[string]any{}, nil
	case "session/setThoughtLevel":
		if f.setLevelFailure {
			return nil, fmt.Errorf("Reasoning level not supported (test)")
		}
		return map[string]any{}, nil
	case "session/create":
		id := any(f.key)
		if f.key == "" {
			id = params["workspace"].(map[string]any)["workspacePath"]
		}
		resp := map[string]any{"session": map[string]any{"sessionId": id}}
		if f.settings != nil {
			resp["settings"] = f.settings
		}
		return resp, nil
	case "session/send":
		if f.busy > 0 {
			f.busy--
			return nil, fmt.Errorf("sentinelle : session/send → A prompt is already running for this session")
		}
		if f.sendFailure {
			return nil, fmt.Errorf("envoi refusé (test)")
		}
		if f.turnFailure != "" {
			cause := f.turnFailure
			f.stderr += "\n" + cause
			payload := f.failurePayload
			if payload == nil {
				payload = map[string]any{"error": cause}
			}
			go func() {
				f.events <- Event{Type: "turn.failed",
					SessionID: params["sessionId"].(string), Payload: payload}
			}()
			return map[string]any{"accepted": true}, nil
		}
		f.sends = append(f.sends, params["content"].(string))
		retain := f.retain
		done := f.completedPayload
		if done == nil {
			done = map[string]any{}
		}
		go func() {
			if retain != nil {
				<-retain
			}
			f.events <- Event{Type: "turn.completed",
				SessionID: params["sessionId"].(string), Payload: done}
		}()
		return map[string]any{"accepted": true}, nil
	}
	return map[string]any{}, nil
}

func (f *fakeEngine) Events() <-chan Event { return f.events }
func (f *fakeEngine) LastError() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stderr
}
func (f *fakeEngine) Alive() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.closed
}
func (f *fakeEngine) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

func (f *fakeEngine) howMany(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.calls {
		if m == method {
			n++
		}
	}
	return n
}

func (f *fakeEngine) a(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.calls {
		if m == method {
			return true
		}
	}
	return false
}

// holdBench: a minimal ZCode + injected engine. The fake built-in is set
// automatically (acceptance testing: without it, the bench depended on the real
// ZCODE_BUILTIN_PROVIDER_CONFIG_FILE of the machine running the tests).
func holdBench(t *testing.T, fake *fakeEngine) (*ZCode, *zcodeDelivery, *launchedConversation) {
	t.Helper()
	outsideDevMachine(t)
	d := t.TempDir()
	conf := pyjson.New()
	z := &ZCode{gitRoot: fakeRepo, checked: tickedProject, machine: &simulatedMachine{},
		base: filepath.Join(d, "absente.sqlite"), mailboxes: filepath.Join(d, "mailbox"),
		stateDir: filepath.Join(d, "etat"), conf: conf, metrics: map[string]datedMetric{},
		launchedList: map[string]*launchedConversation{}, Journal: func(string) {}}
	z.holding.build = func(SentinelConfig) (EngineHold, error) { return fake, nil }
	r := &launchedConversation{Job: "j1", Key: "sess_tenue", Folder: "/w",
		LaunchedAt: float64(time.Now().Unix())}
	z.launchedList[r.Job] = r
	box := filepath.Join(d, "mailbox", r.Key)
	for _, s := range []string{"unread", "read", "tmp"} {
		_ = os.MkdirAll(filepath.Join(box, s), 0o700)
	}
	l := &zcodeDelivery{tool: z, key: r.Key, unread: filepath.Join(box, "unread"),
		read: filepath.Join(box, "read"), tmp: filepath.Join(box, "tmp")}
	return z, l, r
}

func depositMessage(t *testing.T, unread, contents string) string {
	t.Helper()
	p := filepath.Join(unread, fmt.Sprintf("%013d-agora-test.json", time.Now().UnixNano()))
	env := map[string]any{"version": 1, "messageId": "agora-test", "fromSessionId": "agora",
		"toSessionId": "x", "content": contents, "createdAt": "2026-10-05T19:00:00Z"}
	b, _ := json.Marshal(env)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// every spawned conversation is held, without a setting.
func TestHoldByDefault(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : TENUE")
	z.handleHold(r, l)
	if !r.Hold || len(fake.sends) != 1 {
		t.Fatalf("la tenue prend la conversation sans réglage : tenue=%v envois=%v", r.Hold, fake.sends)
	}
}

func TestHoldOneTurnPerEngine(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : TENUE")
	z.handleHold(r, l)
	if !r.Hold {
		t.Fatal("la conversation doit être marquée tenue")
	}
	if len(fake.sends) != 1 || fake.sends[0] == "" {
		t.Fatalf("un tour par le moteur : %v", fake.sends)
	}
	remaining, _ := os.ReadDir(l.unread)
	if len(remaining) != 0 {
		t.Fatal("la boîte est vidée vers read/")
	}
	if r.Turns != 1 {
		t.Fatalf("un tour compté : %d", r.Turns)
	}
	if !fake.a("session/resume") || !fake.a("session/subscribe") {
		t.Fatal("reprise + abonnement faits")
	}
}

// the ordinary failure of a turn: it shows in the log, the message goes back into the
// box, a pause bounds the attempts — and the next wake-up RETRIES THE HOLDING (never
// a switch to another mode). The resumable failure closes NEITHER the session NOR the
// engine — the resume reuses the live engine (resume), starts a new one if its own is
// dead, and spaces out at each failure.
func TestHoldTurnFailureRetriesHold(t *testing.T) {
	fake := newFakeEngine()
	fake.sendFailure = true
	z, l, r := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write
	depositMessage(t, l.unread, "Réponds juste : TENUE")
	z.handleHold(r, l)
	if r.Hold {
		t.Fatal("échec du tour : plus de tenue en attendant la reprise")
	}
	remaining, _ := os.ReadDir(l.unread)
	if len(remaining) != 1 {
		t.Fatal("le message revient dans unread/")
	}
	if !time.Now().Before(r.nextTry) {
		t.Fatal("une pause d'erreur borne les essais")
	}
	if n := j.with("hold failure"); n != 1 {
		t.Fatalf("l'échec se voit au journal : %d (%v)", n, j.lines)
	}
	if fake.a("session/close") || fake.closed {
		t.Fatal("échec reprisable : session et moteur restent à la reprise")
	}
	pause1 := time.Until(r.nextTry)
	// the repeated failures stay on the holding: the SAME live engine resumes the session
	// (resume), without a new factory
	r.nextTry = time.Time{}
	z.handleHold(r, l)
	if fake.howMany("session/send") != 2 || account(l.unread) != 1 {
		t.Fatalf("le réveil suivant retente la tenue : %d envois, %d non lus",
			fake.howMany("session/send"), account(l.unread))
	}
	z.holding.mu.Lock()
	mt := z.holding.byFolder[r.Folder]
	z.holding.mu.Unlock()
	if mt == nil || mt.m != EngineHold(fake) {
		t.Fatal("le MÊME moteur vivant est réemployé (pas de fabrique)")
	}
	pause2 := time.Until(r.nextTry)
	if pause2 < pause1+30*time.Second {
		t.Fatalf("les reprises s'espacent (%s puis %s)", pause1, pause2)
	}
	if n := j.with("hold failure"); n != 2 {
		t.Fatalf("chaque échec se voit : %d (%v)", n, j.lines)
	}
	// the breakdown repaired: the message goes through the same engine, counter reset
	fake.mu.Lock()
	fake.sendFailure = false
	fake.mu.Unlock()
	r.nextTry = time.Time{}
	z.handleHold(r, l)
	if len(fake.sends) != 1 || account(l.unread) != 0 || !r.Hold {
		t.Fatalf("la panne réparée, le message part : %v, %d non lus, tenue=%v",
			fake.sends, account(l.unread), r.Hold)
	}
	z.lmu.Lock()
	trials := r.resumeAttempts
	z.lmu.Unlock()
	if trials != 0 {
		t.Fatalf("un tour rendu remet le compteur d'échecs à zéro : %d", trials)
	}
	// the engine DIES (cut, crash): the next wake-up starts a new one and the session is
	// resumed there (zcode --resume) — nothing is lost
	fake.Close()
	fresh := newFakeEngine()
	z.holding.build = func(SentinelConfig) (EngineHold, error) { return fresh, nil }
	depositMessage(t, l.unread, "Réponds juste : TENUE")
	z.handleHold(r, l)
	if len(fresh.sends) != 1 || !fresh.a("session/resume") || account(l.unread) != 0 {
		t.Fatalf("moteur mort : reprise sur un moteur neuf (%v, resume=%v, %d non lus)",
			fresh.sends, fresh.a("session/resume"), account(l.unread))
	}
}

// the engine that does not start: visible failure, message kept, new attempt on the
// holding after the pause — never a switch.
func TestHoldEngineThatDoesNotStart(t *testing.T) {
	outsideDevMachine(t)
	d := t.TempDir()
	j := &testJournal{}
	startups := 0
	z := &ZCode{gitRoot: fakeRepo, machine: &simulatedMachine{}, base: filepath.Join(d, "absente.sqlite"),
		mailboxes: filepath.Join(d, "mailbox"), stateDir: filepath.Join(d, "etat"),
		conf: pyjson.New(), metrics: map[string]datedMetric{},
		launchedList: map[string]*launchedConversation{}, Journal: j.write,
		holding: holding{byFolder: map[string]*heldEngine{},
			build: func(SentinelConfig) (EngineHold, error) {
				startups++
				return nil, errors.New("le moteur refuse de démarrer (test)")
			}}}
	r := &launchedConversation{Job: "j1", Key: "sess_panne", Folder: "/w",
		LaunchedAt: float64(time.Now().Unix())}
	z.launchedList[r.Job] = r
	box := filepath.Join(d, "mailbox", r.Key)
	l := &zcodeDelivery{tool: z, key: r.Key, unread: filepath.Join(box, "unread"),
		read: filepath.Join(box, "read"), tmp: filepath.Join(box, "tmp")}
	for _, s := range []string{l.unread, l.read, l.tmp} {
		if err := os.MkdirAll(s, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	depositMessage(t, l.unread, "Réponds juste : PANNE")
	for i := 1; i <= 3; i++ {
		z.drive(l) // the real entry point
		if account(l.unread) != 1 {
			t.Fatalf("essai %d : le message est gardé dans la boîte", i)
		}
		if r.Hold || !time.Now().Before(r.nextTry) {
			t.Fatalf("essai %d : échec visible, pause posée (tenue=%v)", i, r.Hold)
		}
		r.nextTry = time.Time{} // get past the pause
	}
	if startups != 3 {
		t.Fatalf("chaque essai retente le moteur : %d démarrages", startups)
	}
	if n := j.with("hold failure (moteur)"); n != 3 {
		t.Fatalf("chaque échec se voit : %d (%v)", n, j.lines)
	}
	// the engine comes back: the conversation starts again on the holding, nothing else
	fake := newFakeEngine()
	z.holding.build = func(SentinelConfig) (EngineHold, error) { return fake, nil }
	z.drive(l)
	if len(fake.sends) != 1 || account(l.unread) != 0 || !r.Hold {
		t.Fatalf("moteur revenu : le message part par la tenue (%v, %d non lus, tenue=%v)",
			fake.sends, account(l.unread), r.Hold)
	}
}

// A turn cut by a restart of the connector (engine killed in mid-flight): its
// orphaned "in progress" messages go back into the box, and this wake-up takes them
// up.
func TestHoldRecoversOrphanMessages(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	name := depositMessage(t, l.unread, "Réponds juste : ORPHELIN")
	d := z.inProgressFolder(r.Key)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, filepath.Join(d, filepath.Base(name))); err != nil {
		t.Fatal(err)
	}
	z.lmu.Lock()
	r.Ongoing = []string{filepath.Base(name)}
	z.lmu.Unlock()
	z.handleHold(r, l)
	if len(fake.sends) != 1 || !strings.Contains(fake.sends[0], "ORPHELIN") {
		t.Fatalf("le message orphelin repart par la tenue : %v", fake.sends)
	}
	if account(d) != 0 || account(l.unread) != 0 {
		t.Fatalf("plus rien en attente : encours=%d non lus=%d", account(d), account(l.unread))
	}
	z.lmu.Lock()
	ongoing := len(r.Ongoing)
	z.lmu.Unlock()
	if ongoing != 0 {
		t.Fatalf("plus de reste en cours : %d", ongoing)
	}
}

// outsideDevMachine: throwaway HOME and fake built-in — neither the real ZCode
// installation, nor the real state of the machine, nor the variables set by a ZCode
// session. Set by holdBench; benches that do not go through it set it themselves.
func outsideDevMachine(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	builtin := home + "/zcode-builtin.json"
	write(t, builtin, fakeBuiltin)
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", builtin)
}

func TestHoldTerminateCutsEngine(t *testing.T) {
	fake := newFakeEngine()
	z, _, r := holdBench(t, fake)
	if _, orElse, err := z.startHold(r); err != nil {
		t.Fatalf("tenir : %s %v", orElse, err)
	}
	r.Terminated = true
	if _, err := z.Terminate(map[string]any{"session_key": r.Key}); err != nil {
		t.Fatalf("terminer : %v", err)
	}
	if !fake.a("session/close") {
		t.Fatal("la session est fermée dans le moteur")
	}
	if !fake.closed {
		t.Fatal("le moteur seul est coupé (plus de conversation tenue)")
	}
}

func TestHoldByDriveWithoutBlocking(t *testing.T) {
	// The expert's proof: piloter takes lmu then calls the holding which takes lmu again
	// — a mutex is not reentrant. The fix releases it BEFORE.
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : PILOTER")
	done := make(chan struct{})
	go func() {
		z.drive(l) // the REAL entry point, lock included
		close(done)
	}()
	select {
	case <-done:
		if !r.Hold || r.Turns != 1 {
			t.Fatalf("état : tenue=%v tours=%d", r.Hold, r.Turns)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("piloter bloqué — interblocage (relecture expert, point 1)")
	}
	// The lock must be free afterwards: Start must get through.
	z.lmu.Lock()
	_ = r.Job
	z.lmu.Unlock()
}
