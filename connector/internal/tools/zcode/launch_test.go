package zcode

// spawn and wake-up, without process or database (simulated machine and engine,
// temporary directories). Holding only: an engine that does not start makes the
// action fail, nothing switches over.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

type simulatedMachine struct {
	contract.Machine
}

// Name: "linux" (LaunchCondition/TerminateCondition depend on it; before, they read
// `runtime.GOOS` directly).
func (m *simulatedMachine) Name() string { return "linux" }

// DetachedLaunchProven: true, like the real Linux machine
// (LaunchCondition/TerminateCondition no longer compare Name()).
func (m *simulatedMachine) DetachedLaunchProven() bool { return true }

// outageBench: a ZCode whose engine never starts — holding impossible, to see it fail
// without ever switching over (never the real binary in a test).
func outageBench(t *testing.T) (*ZCode, *testJournal) {
	t.Helper()
	d := t.TempDir()
	j := &testJournal{}
	z := &ZCode{gitRoot: fakeRepo, checked: tickedProject, machine: &simulatedMachine{}, base: filepath.Join(d, "absente.sqlite"),
		mailboxes: filepath.Join(d, "mailbox"), stateDir: filepath.Join(d, "etat"), conf: pyjson.New(),
		metrics: map[string]datedMetric{}, launchedList: map[string]*launchedConversation{},
		Journal: j.write, holding: holding{byFolder: map[string]*heldEngine{},
			build: func(SentinelConfig) (EngineHold, error) {
				return nil, engineError
			}}}
	return z, j
}

var engineError = &holdError{"le moteur refuse de démarrer (test)"}

// holdError: a holding error that displays properly in the log.
type holdError struct{ msg string }

func (e *holdError) Error() string { return e.msg }

func TestLaunchEnv(t *testing.T) {
	env := strings.Join(LaunchEnv([]string{"PATH=/bin", "ZCODE_SESSION_ID=sess_parent", "AGORA_SESSION_ID=3",
		"AGORA_OFF=1"}, map[string]string{"A": "b"}, "relecteur"), " ")
	for _, expected := range []string{"PATH=/bin", "A=b", "AGORA_ROLE=relecteur", "ZCODE_MESSAGE_ENABLED=1", "ELECTRON_RUN_AS_NODE=1"} {
		if !strings.Contains(env, expected) {
			t.Errorf("env sans %s : %s", expected, env)
		}
	}
	for _, discarded := range []string{"sess_parent", "AGORA_SESSION_ID", "AGORA_OFF"} {
		if strings.Contains(env, discarded) {
			t.Errorf("env avec %s : %s", discarded, env)
		}
	}
}

// file counter of a box directory (counts Agora's like the others: tests write
// nothing else there).
func account(d string) int { return len(files(d)) }

// Holding impossible: the action fails with its cause (Agora knows it, the
// instruction is not silently lost), the conversation is forgotten — no fallback to
// another mode.
func TestLaunchImpossibleHoldFails(t *testing.T) {
	z, j := outageBench(t)
	launched, err := z.Launch(contract.Launch{Folder: t.TempDir(), Instruction: "Accueil", Binary: "/x/zcode"})
	if launched != nil {
		t.Fatalf("aucune session rendue : %+v", launched)
	}
	e, ok := err.(*contract.Failure)
	if !ok || !strings.Contains(e.Reason, "moteur") || !strings.Contains(e.Reason, "le moteur refuse de démarrer") {
		t.Fatalf("un échec avec la cause du moteur : %+v %v", launched, err)
	}
	z.lmu.Lock()
	forgottenOnes := len(z.launchedList)
	z.lmu.Unlock()
	if forgottenOnes != 0 {
		t.Fatalf("la conversation sans moteur est oubliée : %d", forgottenOnes)
	}
	if j.with("hold did not start") != 1 {
		t.Fatalf("journalisé : %v", j.lines)
	}
	// input refusals stay refusals (nothing to retry)
	if _, err := z.Launch(contract.Launch{Folder: "/nulle/part", Instruction: "x", Binary: "/x/zcode"}); err == nil {
		t.Error("dossier absent accepté")
	}
	if _, err := z.Launch(contract.Launch{Folder: t.TempDir(), Instruction: "-x", Binary: "/x/zcode"}); err == nil {
		t.Error("consigne en tiret acceptée")
	}
}

func TestCapabilitiesLaunchTerminate(t *testing.T) {
	z, _ := outageBench(t)
	inst := &contract.Installation{Tool: Tool, Binary: "/x/zcode"}
	e := contract.CapabilitiesOf(z, contract.LevelTool, contract.ScopeInstallation, inst)
	for _, id := range []string{"agora/host.session.spawn", "agora/session.terminate"} {
		if _, ok := e[id].(contract.Yes); !ok {
			t.Errorf("%s : %v", id, e[id])
		}
	}
}

// A conversation opened in the desktop application (not spawned by the connector):
// the mailbox as before, never touched.
func TestDesktopConversationUnchanged(t *testing.T) {
	z, _ := outageBench(t)
	box := filepath.Join(z.mailboxes, "sess_bureau")
	l := &zcodeDelivery{tool: z, key: "sess_bureau", unread: filepath.Join(box, "unread"),
		read: filepath.Join(box, "read"), tmp: filepath.Join(box, "tmp"), clock: now,
		expectedSet: map[string]bool{}, entered: map[string]bool{}, renderedSet: map[string]bool{},
		stop: make(chan struct{})}
	for _, d := range []string{l.unread, l.read, l.tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = l.Deliver("message", map[string]any{"id": 1})
	z.drive(l)
	if account(l.unread) != 1 || z.WokenByConnector("sess_bureau") {
		t.Errorf("conversation du bureau touchée : %d non lus", account(l.unread))
	}
}

// The table of spawned ones survives a restart of the connector. The PERSISTED
// holding stays there (a detached engine may have survived) — it is the connector's
// resume that decides: without a re-adopted engine, the conversation becomes
// unheld again (resumed on wake-up, as before).
func TestTableSurvivesRestart(t *testing.T) {
	z, _ := outageBench(t)
	z.lmu.Lock()
	r := &launchedConversation{Job: "j1", Key: "sess_x", Folder: "/w",
		Hold: true, LaunchedAt: float64(1)}
	z.launchedList[r.Job] = r
	z.persist()
	z.lmu.Unlock()
	z2 := &ZCode{stateDir: z.stateDir, Journal: func(string) {}}
	z2.loadLaunched()
	kept := z2.byKey("sess_x")
	if kept == nil {
		t.Fatal("table des lancées non relue")
	}
	if !kept.Hold {
		t.Fatal("la tenue persistée reste (un moteur détaché a pu survivre)")
	}
	// the connector starts, nothing to re-adopt: the holding falls
	z2.ResumeTurns()
	if kept.Hold {
		t.Fatal("sans moteur réadopté, la tenue se refait au premier réveil")
	}
	if !z2.WokenByConnector("sess_x") {
		t.Fatal("la conversation reste lancée par le connecteur")
	}
}
