package claude

// (C) a message is no longer lost while Claude is logged out on the machine;
// (D) a live resume of a conversation ended by Agora becomes wakeable again.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// jobState: writes ~/.claude/jobs/<job>/state.json (simulated).
func simulatedJobState(t *testing.T, b *bench, job, state, detail, needs string) {
	t.Helper()
	d := filepath.Join(b.c.root, "jobs", job)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	bytesList, _ := json.Marshal(map[string]string{"state": state, "detail": detail, "needs": needs})
	if err := os.WriteFile(filepath.Join(d, "state.json"), bytesList, 0o600); err != nil {
		t.Fatal(err)
	}
}

// credentials: .credentials.json with a token, dated `modif`.
func credentials(t *testing.T, b *bench, modTime time.Time) {
	t.Helper()
	p := filepath.Join(b.c.root, ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"claudeAiOauth":{"accessToken":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func bgCount(cli *simulatedCLI) int {
	n := 0
	for _, l := range cli.lines() {
		if strings.Contains(l, "--bg --resume") {
			n++
		}
	}
	return n
}

// (C, b) A real night: the `--bg` wake-up "succeeds" (code 0, text in the
// transcript) but the task stops on the login. The messages go back to the queue;
// neither -p fallback nor outage; the watch no longer wakes until the login
// returns (credentials rewritten), then delivers.
func TestWakeBlockedOnLoginKeepsMessage(t *testing.T) {
	b, cli, transcript := bgBench(t)
	credentials(t, b, time.Now().Add(-time.Hour))
	response := cli.response
	cli.response = func(cmd []string) (int, string) {
		code, out := response(cmd)
		if c := withoutScope(cmd); len(c) > 2 && c[1] == "--bg" {
			simulatedJobState(t, b, bgJob, "blocked", "Login reached its time limit", "login required — run /login · Login reached its time limit")
		}
		return code, out
	}
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("Où ça en est ? message de Clara", map[string]any{"id": 65036}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if bgCount(cli) != 1 {
		t.Fatalf("réveil attendu : %q", cli.lines())
	}
	if n, e := account(b.c.pendingFolder(bgKey)), account(b.c.inProgressFolder(bgKey)); n != 1 || e != 0 {
		t.Fatalf("le message doit revenir dans la file : %d en attente, %d en cours", n, e)
	}
	b.c.lmu.Lock()
	r := b.c.byKey(bgKey)
	fallbackValue, failures, failure := r.printFallback, r.bgFailures, r.failingSince
	r.nextTry = time.Time{} // the failure pause has elapsed
	b.c.lmu.Unlock()
	if fallbackValue || failures != 0 || !failure.IsZero() {
		t.Errorf("un réveil bloqué sur le login n'est pas un raté : repli %v, échecs %d, série %v", fallbackValue, failures, failure)
	}
	// Still logged out: the watch holds back, without starting anything.
	b.c.drive(l)
	if bgCount(cli) != 1 {
		t.Fatalf("déconnecté, aucun réveil : %q", cli.lines())
	}
	// Neither outage nor detachment, even past the thresholds.
	if _, outage := b.c.wakeInOutage(bgKey, time.Now().Add(noAttemptThreshold+time.Hour)); outage {
		t.Error("une déconnexion n'est pas une panne de la session")
	}
	if v, why, end := l.Pulse(); !v || end || !strings.Contains(why, LoggedOutReason) {
		t.Errorf("pouls pendant la déconnexion : %v %q %v", v, why, end)
	}
	// Logged in again (credentials rewritten): the message goes out.
	credentials(t, b, time.Now().Add(time.Second))
	simulatedJobState(t, b, bgJob, "working", "Répondre dans le fil", "")
	cli.response = response
	b.c.drive(l)
	if bgCount(cli) != 2 {
		t.Fatalf("au retour de la connexion, réveil attendu : %q", cli.lines())
	}
	if n, e := account(b.c.pendingFolder(bgKey)), account(b.c.inProgressFolder(bgKey)); n != 0 || e != 0 {
		t.Errorf("après le retour : %d en attente, %d en cours", n, e)
	}
	_ = transcript
}

// Without credentials on disk (keychain), the daemon file alone holds nothing
// back: it is never reset, it would lie.
func TestDaemonWithoutCredentialsDoesNotHold(t *testing.T) {
	b, _, _ := bgBench(t)
	if err := os.MkdirAll(b.c.root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.c.root, "daemon-auth-status.json"),
		[]byte(`{"status":"auth_required","since":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := b.c.logout(); r != "" {
		t.Errorf("sans identifiants sur disque : %q", r)
	}
}

// (C) The -p turn that hits the login does not open a failure streak.
func TestPrintTurnBlockedOnLogin(t *testing.T) {
	b := newBench(t)
	key := "cse_07LoGiN"
	b.known("job1", key, t.TempDir())
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("bonjour, un message assez long pour un marqueur", map[string]any{"id": 9}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if b.turnCount() != 1 {
		t.Fatalf("tour -p attendu : %d", b.turnCount())
	}
	turn := b.last()
	if err := os.WriteFile(turn.output, []byte(`{"is_error":true,"result":"Login reached its time limit · Please run /login"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b.m.put(turn.pid, false)
	b.c.turnEnd(b.c.launchedByKey(key))
	b.c.lmu.Lock()
	r := b.c.byKey(key)
	failure := r.failingSince
	b.c.lmu.Unlock()
	if !failure.IsZero() {
		t.Error("le login n'est pas une panne de la conversation")
	}
	if account(b.c.pendingFolder(key)) != 1 {
		t.Error("le message revient dans la file")
	}
	if b.c.logout() == "" {
		t.Error("le poste doit être noté déconnecté")
	}
}

// resumeMachine: ProcessStart follows the live ones (dead: "").
type resumeMachine struct{ *simulatedMachine }

func (m resumeMachine) ProcessStart(pid int) (string, error) {
	if v, _ := m.ProcessAlive(pid, ""); v {
		return "42", nil
	}
	return "", nil
}

// (D) A live resume erases the `termine` mark; the process Agora was stopping,
// or a dead process, does not erase it.
func TestResumeMakesWakeable(t *testing.T) {
	b := newBench(t)
	b.c.machine = resumeMachine{b.m}
	key := "d064d9bd-9dc1-45aa-9886-71036c1d8313"
	b.known("d064d9bd", key, t.TempDir())
	b.m.put(500, true) // the process Agora is stopping
	b.c.lmu.Lock()
	r := b.c.byKey(key)
	r.Terminated, r.endPIDs = true, map[int]string{500: "42"}
	b.c.lmu.Unlock()

	b.c.reopenIfResumed(key, 500)
	b.c.reopenIfResumed(key, 600) // dead
	if b.c.WokenByConnector(key) {
		t.Fatal("ni le processus arrêté ni un mort ne rouvrent la conversation")
	}
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	if _, why, end := l.Pulse(); !end || !strings.Contains(why, "ended by Agora") {
		t.Fatalf("terminée : %q %v", why, end)
	}
	b.m.put(700, true) // the resume
	b.c.reopenIfResumed(key, 700)
	if !b.c.WokenByConnector(key) {
		t.Fatal("la reprise vivante doit rendre la conversation réveillable")
	}
	if v, why, end := l.Pulse(); !v || end || strings.Contains(why, "terminée") {
		t.Errorf("pouls d'une reprise retirée par le démon : %v %q %v", v, why, end)
	}
	// Persisted: a restarted connector keeps it wakeable.
	b.c.loadLaunched()
	if !b.c.WokenByConnector(key) {
		t.Error("la marque effacée doit l'être sur disque")
	}
}

// (D) Refresh: only a new Agora session on the key counts (a compaction of
// the served session, same number, reopens nothing).
func TestResumeByUpdate(t *testing.T) {
	b := newBench(t)
	b.c.machine = resumeMachine{b.m}
	key := "cle-reprise-maj"
	b.known("jobm", key, t.TempDir())
	b.m.put(800, true)
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	l.sid, l.pid = 2110, 800
	b.c.lmu.Lock()
	b.c.byKey(key).Terminated = true
	b.c.lmu.Unlock()
	l.Refresh(signalOf(2110, 800))
	if b.c.WokenByConnector(key) {
		t.Fatal("même session : rien n'est rouvert")
	}
	l.Refresh(signalOf(2122, 800))
	if !b.c.WokenByConnector(key) {
		t.Error("nouvelle session vivante sur la clé : réveillable")
	}
}

func signalOf(sid int64, pid int) contract.Signal {
	return contract.Signal{SessionID: sid, WithSessionID: true, PID: pid, WithPID: true}
}
