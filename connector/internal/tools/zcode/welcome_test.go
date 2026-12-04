package zcode

// (moved from `internal/delivery`: ZCode's welcome now lives in this package,
// behind contract.CustomWelcome): a conversation spawned by the connector has
// no watch to start, and it listens; the others keep the watch. The `holdBench`
// bench (hold_test.go) provides a real `*ZCode` and its fake engine — the spawned
// conversation is born held (holding only).
//
// This file no longer imports `internal/delivery` — StartWelcome is called
// directly, with fakes of contract.WelcomeContext and contract.DelivererWelcome
// (below) rather than a real delivery.Welcome/Deliverer. What this no longer covers
// (the way the real Deliverer computes "ecoute" for a session with
// contract.ConnectorWakeup) is tested in `internal/delivery`
// (TestConnectorWakeupListenRequest), where it belongs: it is its computation,
// not ZCode's.

import (
	"agora/connector/internal/v3fake"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// CommandLine: a plausible ZCode process line, so that the
// contract.ChecksProcess check (IsZCode) passes in these tests.
func (m *simulatedMachine) CommandLine(int) ([]string, error) { return []string{"zcode-cli"}, nil }

type trialLock struct{}

func (trialLock) Release() error { return nil }

// Lock: always free (OpenDelivery needs it).
func (m *simulatedMachine) Lock(string) (contract.Lock, error) { return trialLock{}, nil }

// trialWelcomeContext: contract.WelcomeContext, a light double of
// `*delivery.Welcome` — what StartWelcome reads from it, without the core.
type trialWelcomeContext struct {
	root      string
	deliverer contract.DelivererWelcome
	paths     *[]string          // the paths requested from Agora, if they need re-reading
	declared  *[]contract.Signal // the declared signals, if they need re-reading
	tool      contract.Tool      // what it receives at rest (PartialWakeup)
}

func (a trialWelcomeContext) RootOf(string) string { return a.root }
func (a trialWelcomeContext) Declare(sig contract.Signal, repo string, pause bool) (any, error) {
	if a.declared != nil {
		*a.declared = append(*a.declared, sig)
	}
	return pyjson.O("session_id", 80, "code", "abc", "identity", pyjson.O("name", "d-zcode", "handle", "d-zcode@m")), nil
}
func (a trialWelcomeContext) Do(method, path string, body any, _ time.Duration, _ int64) (any, error) {
	// fails on a call the server contract would not understand.
	if _, err := v3fake.Back(method, path, body); err != nil {
		panic(err)
	}
	if a.paths != nil {
		*a.paths = append(*a.paths, path)
	}
	if strings.Contains(path, "/welcome") {
		return pyjson.O("text", "fiche"), nil
	}
	return pyjson.New(), nil
}
func (trialWelcomeContext) IdentityLine(ident *pyjson.Object, sid int64, code, role string) string {
	return fmt.Sprintf("identité %s (session %d)", pyjson.Str(ident.Get("name")), sid)
}

// WelcomeSheetPath: the form of `delivery.WelcomeSheetPath` (which this package does not
// import; its path is tested in `internal/delivery`).
func (trialWelcomeContext) WelcomeSheetPath(sid int64, source string) string {
	return fmt.Sprintf("/api/v3/sessions/%d/welcome?format=json&access=command", sid)
}
func (trialWelcomeContext) Record(string) {}
func (trialWelcomeContext) ValidateSignal(sig contract.Signal) (contract.Signal, error) {
	return sig, nil
}

// BoundWelcome: no ceiling here (the measure and its fallbacks are tested in
// `internal/delivery`, servi_test.go) — the join only.
func (trialWelcomeContext) BoundWelcome(_, _ string, _ int64, _ string, before []string, sheet string, after []string) (string, bool) {
	return strings.Join(append(append(append([]string{}, before...), sheet), after...), "\n"), false
}
func (trialWelcomeContext) AgoraAddress() string                     { return "https://agora.test" }
func (trialWelcomeContext) BinaryPath() string                       { return "/x/agora" }
func (a trialWelcomeContext) DelivererOf() contract.DelivererWelcome { return a.deliverer }

// WakeupLines: the texts of contract/wakeup.go, without the mode (the real one,
// `delivery.Welcome.WakeupLines`, has its tests in livraison).
func (a trialWelcomeContext) WakeupLines(sig contract.Signal, _ int64, wasDelivered bool, reason string) []string {
	if wasDelivered {
		return []string{contract.DeliveredWakeupLine(contract.IdleWakeup(a.tool, sig.Key))}
	}
	return []string{contract.NoWakeupLine(reason)}
}

// trialDelivererWelcome: contract.DelivererWelcome, a light double of
// `*delivery.Deliverer`.
type trialDelivererWelcome struct {
	calls []contract.Signal
}

func (l *trialDelivererWelcome) ServeSignal(sig contract.Signal, _ int, _ bool, _ bool) (string, error) {
	l.calls = append(l.calls, sig)
	return "livrée par le connecteur de la machine", nil
}

// TestWatchLine: the idle watch instruction (formerly `livraison.LigneVeille`,
// moved here) for a conversation that is not restarted by the connector — the other
// branch of StartWelcome, not covered by TestAccueilZCodeLanceeSansVeille
// (which needs a real ZCode database for the "desktop" conversation).
func TestWatchLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	txt := watchLine("/x/agora", "sess_bureau", 80, true)
	if !strings.Contains(txt, "agora attendre --session sess_bureau --agora-session 80") {
		t.Fatalf("commande absente : %s", txt)
	}
	if b, err := os.ReadFile(ZCodeWatchFile("sess_bureau")); err != nil || !strings.Contains(string(b), "agora attendre") {
		t.Fatalf("fichier de veille : %v %q", err, b)
	}
	if d := watchLine("/x/agora", "sess_degrade", 80, false); !strings.Contains(d, "DEGRADED") {
		t.Fatalf("sans boîte : %s", d)
	}
}

// zcodeDesktop: a `*ZCode` without a spawned conversation (the "desktop" case); its
// watch is written under a temporary HOME.
func zcodeDesktop(t *testing.T) *ZCode {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return &ZCode{machine: &simulatedMachine{}, launchedList: map[string]*launchedConversation{}, Journal: func(string) {}, gitRoot: fakeRepo}
}

// ZCode requests the `commande` welcome sheet of all tools, without a `curl` block
// or conduct reminder, and its pushed messages carry the `commande` footer.
func TestZCodeWelcomeSheetCommand(t *testing.T) {
	z := zcodeDesktop(t)
	var paths []string
	deliverer := &trialDelivererWelcome{}
	a := trialWelcomeContext{root: "/d/depot", deliverer: deliverer, paths: &paths}
	sig := contract.Signal{Tool: "zcode", Key: "sess_bureau", PID: 4242, WithPID: true, Cwd: "/d/depot",
		Source: "startup", Inbox: true, WithInbox: true}
	r := z.StartWelcome(a, sig, 999, true, false)
	sheet := ""
	for _, c := range paths {
		if strings.Contains(c, "/welcome") {
			sheet = c
		}
	}
	if sheet != a.WelcomeSheetPath(80, "startup") || !strings.Contains(sheet, "access=command") {
		t.Errorf("fiche demandée : %q (chemins : %v)", sheet, paths)
	}
	for _, missing := range []string{"curl", "X-Agora-Token", "Rappel de conduite"} {
		if strings.Contains(r.Output, missing) {
			t.Errorf("%q dans la sortie : %s", missing, r.Output)
		}
	}
	if !strings.Contains(r.Output, "fiche") || !strings.Contains(r.Output, "Idle watch") {
		t.Errorf("fiche ou veille absente : %s", r.Output)
	}
	if len(deliverer.calls) != 1 || deliverer.calls[0].Access != "commande" {
		t.Fatalf("signal confié au livreur : %+v", deliverer.calls)
	}
}

// a conversation spawned by the connector carries its action number in its
// declaration (the table of spawned ones), with its role.
func TestZCodeWelcomeAction(t *testing.T) {
	z := zcodeDesktop(t)
	z.launchedList["zcode-1-1"] = &launchedConversation{Job: "zcode-1-1", Key: "sess_lancee", Role: "Accueil lot 2", Action: 1050}
	var declared []contract.Signal
	a := trialWelcomeContext{root: "/d/depot", deliverer: &trialDelivererWelcome{}, declared: &declared}
	z.StartWelcome(a, contract.Signal{Tool: "zcode", Key: "sess_lancee", PID: 4242, WithPID: true, Cwd: "/d/depot",
		Source: "startup"}, 999, true, false)
	z.StartWelcome(a, contract.Signal{Tool: "zcode", Key: "sess_bureau", PID: 4242, WithPID: true, Cwd: "/d/depot",
		Source: "startup"}, 999, true, false)
	if len(declared) != 2 || declared[0].Action != 1050 || declared[0].Role != "Accueil lot 2" || declared[1].Action != 0 {
		t.Fatalf("%+v", declared)
	}
}

// a received welcome sheet carries the server's identity line; the connector's only
// precedes what is not a welcome sheet (a resume).
func TestZCodeWelcomeSingleIdentity(t *testing.T) {
	z := zcodeDesktop(t)
	a := trialWelcomeContext{root: "/d/depot", deliverer: &trialDelivererWelcome{}}
	sig := contract.Signal{Tool: "zcode", Key: "sess_bureau", PID: 4242, WithPID: true, Cwd: "/d/depot",
		Source: "startup", Inbox: true, WithInbox: true}
	if r := z.StartWelcome(a, sig, 999, true, false); strings.Contains(r.Output, "identité d-zcode") ||
		!strings.HasPrefix(r.Output, "fiche") {
		t.Errorf("démarrage : %s", r.Output)
	}
	sig.Source = "compact"
	if r := z.StartWelcome(a, sig, 999, true, false); !strings.HasPrefix(r.Output, "identité d-zcode (session 80)\nResumed (compact)") {
		t.Errorf("reprise : %s", r.Output)
	}
}
