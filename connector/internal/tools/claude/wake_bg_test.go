package claude

// The wake-up of a conversation spawned by Agora as a background session
// (`claude --bg --resume`), outside the connector's group, and its fallbacks —
// without any real claude process (the CLI is simulated by runCmd, the scope
// by offService).

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// cliCall: a command the connector asked of the simulated CLI.
type cliCall struct {
	cmd    []string
	folder string
}

// simulatedCLI: `claude --bg --resume` (and stop, rm, agents); reponse returns
// the code and the output, and may write to the transcript.
type simulatedCLI struct {
	mu       sync.Mutex
	calls    []cliCall
	response func(cmd []string) (int, string)
}

func (s *simulatedCLI) execute(cmd []string, folder string, _ []string, _ time.Duration) (int, string, string, error) {
	s.mu.Lock()
	s.calls = append(s.calls, cliCall{append([]string(nil), cmd...), folder})
	f := s.response
	s.mu.Unlock()
	if f == nil {
		return 0, "", "", nil
	}
	code, out := f(cmd)
	return code, out, "", nil
}

func (s *simulatedCLI) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, a := range s.calls {
		out = append(out, strings.Join(a.cmd, " "))
	}
	return out
}

// simulatedScope: the command marked as started in a scope.
func simulatedScope(cmd []string, unit string) []string {
	return append([]string{"scope", unit}, cmd...)
}

// withoutScope: the command as the CLI receives it (scope removed).
func withoutScope(cmd []string) []string {
	if len(cmd) >= 2 && cmd[0] == "scope" {
		return cmd[2:]
	}
	return cmd
}

const (
	bgKey = "0402dac4-c35d-4732-bb92-5881f0dd5006"
	bgJob = "0402dac4"
)

// bgBench: the wake-up bench, a conversation spawned by Agora with Remote
// Control, its transcript, a simulated CLI that succeeds (proof written to the
// transcript); a short proof delay.
func bgBench(t *testing.T) (*bench, *simulatedCLI, string) {
	b := newBench(t)
	cli := &simulatedCLI{}
	b.c.runCmd = cli.execute
	b.c.offService = simulatedScope
	old, oldLogin, oldStep := wakeProofTimeout, wakeLoginTimeout, wakeLoginStep
	wakeProofTimeout, wakeLoginTimeout, wakeLoginStep = 200*time.Millisecond, 300*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() {
		b.c.stopWatches()
		wakeProofTimeout, wakeLoginTimeout, wakeLoginStep = old, oldLogin, oldStep
	})
	transcript := filepath.Join(b.c.root, "projects", "-tmp-depot", bgKey+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte(`{"type":"user","message":"ancien"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cli.response = func(cmd []string) (int, string) {
		c := withoutScope(cmd)
		if len(c) > 2 && c[1] == "--bg" {
			f, _ := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0o600)
			fmt.Fprintf(f, "{\"type\":\"user\",\"content\":%q}\n", c[len(c)-1])
			f.Close()
			return 0, "backgrounded · " + bgJob + "\n"
		}
		return 0, ""
	}
	b.c.recordLaunched(bgJob, bgKey, contract.Launch{Folder: t.TempDir(), Permission: "bypassPermissions",
		Role: "roleur", Name: "Expert Agora", RemoteControl: true, Model: "claude-opus-5-5"}, "/x/claude")
	return b, cli, transcript
}

func TestBgResumeCommand(t *testing.T) {
	c := BgResumeCommand("/x/claude", bgKey, "acceptEdits", "Expert Agora", "claude-opus-5-5", "", "aucune", "msg")
	// never --remote-control at wake-up.
	want := "/x/claude --bg --resume " + bgKey + " --permission-mode acceptEdits -n Expert Agora --model claude-opus-5-5 " + withoutIsolation + " msg"
	if strings.Join(c, " ") != want {
		t.Errorf("reprise en arrière-plan : %q", c)
	}
	if c := BgResumeCommand("/x/claude", bgKey, "default", "n", "", "", "aucune", "msg"); strings.Join(c, " ") !=
		"/x/claude --bg --resume "+bgKey+" --permission-mode default -n n "+withoutIsolation+" msg" {
		t.Errorf("sans modèle : %q", c)
	}
	// the effort of the spawn comes back at wake-up.
	if c := BgResumeCommand("/x/claude", bgKey, "default", "n", "", "high", "aucune", "msg"); strings.Join(c, " ") !=
		"/x/claude --bg --resume "+bgKey+" --permission-mode default -n n --effort high "+withoutIsolation+" msg" {
		t.Errorf("avec effort : %q", c)
	}
	// the resume keeps the regime of the spawn. The job is removed first
	// (`claude rm`), it keeps nothing: without `--settings`, the resumed session
	// would fall back to the write refusal (measured, CLI 2.1.319).
	if c := BgResumeCommand("/x/claude", bgKey, "default", "n", "", "", "worktree", "msg"); strings.Join(c, " ") !=
		"/x/claude --bg --resume "+bgKey+" --permission-mode default -n n msg" {
		t.Errorf("isolée : aucun réglage au réveil : %q", c)
	}
}

// Negative proof: without proof in the transcript, the messages go back to
// waiting; on the second failure in a row, the wake-up falls back to the -p turn
// (also outside the connector's group).
func TestBackgroundWakePrintFallbacks(t *testing.T) {
	b, cli, _ := bgBench(t)
	cli.response = func([]string) (int, string) { return 1, "erreur" }
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 40}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		b.c.drive(l)
		if account(b.c.pendingFolder(bgKey)) != 1 || b.turnCount() != 0 {
			t.Fatalf("échec %d : %d en attente, %d tours", i+1, account(b.c.pendingFolder(bgKey)), b.turnCount())
		}
		b.c.lmu.Lock()
		if time.Until(b.c.byKey(bgKey).nextTry) < 10*time.Second {
			t.Errorf("échec %d : pas de pause", i+1)
		}
		b.c.byKey(bgKey).nextTry = time.Time{}
		b.c.lmu.Unlock()
	}
	b.c.drive(l)
	if b.turnCount() != 1 || len(cli.calls) != 2 {
		t.Fatalf("pas de repli -p : %d tours, %q", b.turnCount(), cli.lines())
	}
	r := b.last()
	if r.cmd[0] != "scope" || withoutScope(r.cmd)[1] != "--resume" || withoutScope(r.cmd)[3] != "-p" {
		t.Errorf("repli -p : %q", r.cmd)
	}
	if !journalContains(b, "background wake-up impossible, falling back to -p turn") {
		t.Errorf("repli non journalisé : %q", b.journaled)
	}
}

// The CLI starts a copy (a job other than the conversation's): the copy is
// stopped and removed, the messages put back, nothing is reported as delivered.
func TestBackgroundWakeCopy(t *testing.T) {
	b, cli, _ := bgBench(t)
	cli.response = func(cmd []string) (int, string) {
		if c := withoutScope(cmd); c[1] == "--bg" {
			return 0, "Session already running; started a copy\nbackgrounded · 9b807f52\n"
		}
		return 0, ""
	}
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 41}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	lines := strings.Join(cli.lines(), "\n")
	if !strings.Contains(lines, "/x/claude stop 9b807f52") || !strings.Contains(lines, "/x/claude rm 9b807f52") {
		t.Errorf("copie non arrêtée ni retirée : %s", lines)
	}
	if strings.Contains(lines, "stop "+bgJob) {
		t.Errorf("la conversation d'origine a été arrêtée : %s", lines)
	}
	if account(b.c.pendingFolder(bgKey)) != 1 || !journalContains(b, "copy") {
		t.Errorf("copie : %d en attente, journal %q", account(b.c.pendingFolder(bgKey)), b.journaled)
	}
}

// Negative proof: the conversation is already alive (a registry process carries
// its key, its channel is not yet the one followed) → nothing is started, neither
// --bg nor -p: we wait for its channel.
func TestWakeLiveConversationNothingLaunched(t *testing.T) {
	b, cli, _ := bgBench(t)
	sessions := filepath.Join(b.c.root, "sessions")
	os.MkdirAll(sessions, 0o700)
	os.WriteFile(filepath.Join(sessions, "4242.json"),
		[]byte(`{"pid": 4242, "sessionId": "`+bgKey+`", "procStart": "1"}`), 0o600)
	b.m.put(4242, true)
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "ancienne.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 42}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if len(cli.calls) != 0 || b.turnCount() != 0 || account(b.c.pendingFolder(bgKey)) != 1 {
		t.Errorf("conversation vivante : %q, %d tours, %d en attente", cli.lines(), b.turnCount(), account(b.c.pendingFolder(bgKey)))
	}
}

// Negative proof: transcript absent → clean refusal, one log line, new attempt
// in 15 min (never a loop).
func TestBackgroundWakeTranscriptMissing(t *testing.T) {
	b, cli, transcript := bgBench(t)
	os.Remove(transcript)
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 43}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	b.c.drive(l)
	if len(cli.calls) != 0 || b.turnCount() != 0 || account(b.c.pendingFolder(bgKey)) != 1 {
		t.Fatalf("transcript absent : %q, %d tours", cli.lines(), b.turnCount())
	}
	b.c.lmu.Lock()
	d := time.Until(b.c.byKey(bgKey).nextTry)
	b.c.lmu.Unlock()
	if d < 14*time.Minute || d > 15*time.Minute {
		t.Errorf("nouvel essai dans %s", d)
	}
	if n := countJournal(b, "transcript missing"); n != 1 {
		t.Errorf("journal : %d lignes « transcript absent »", n)
	}
}

// Negative proof: a conversation linked by a hook shim (opened at the terminal
// or on the desktop) is still woken by a -p turn — in a scope.
func TestWakeLinkedConversationAlwaysP(t *testing.T) {
	b, cli, _ := bgBench(t)
	key := "cse_05ReLiEe"
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	l.Refresh(contract.Signal{Cwd: t.TempDir(), Mode: "bypass"})
	// even with a name and Remote Control: the link through a hook shim (not a
	// connector --bg job) is what decides
	b.c.lmu.Lock()
	b.c.byKey(key).Name, b.c.byKey(key).RemoteControl = "terminal", true
	b.c.lmu.Unlock()
	if err := l.Deliver("un message pour la session", map[string]any{"id": 44}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if len(cli.calls) != 0 || b.turnCount() != 1 {
		t.Fatalf("reliée : %q, %d tours", cli.lines(), b.turnCount())
	}
	r := b.last()
	if r.cmd[0] != "scope" || withoutScope(r.cmd)[3] != "-p" {
		t.Errorf("tour -p hors scope : %q", r.cmd)
	}
}

// An entry from before this change (no name nor Remote Control in the table)
// re-reads them from ~/.claude/jobs/<job>/state.json.
func TestBackgroundWakeOldEntry(t *testing.T) {
	b, cli, _ := bgBench(t)
	b.c.lmu.Lock()
	r := b.c.byKey(bgKey)
	r.Name, r.RemoteControl, r.Model = "", false, ""
	b.c.lmu.Unlock()
	d := filepath.Join(b.c.root, "jobs", bgJob)
	os.MkdirAll(d, 0o700)
	os.WriteFile(filepath.Join(d, "state.json"), []byte(`{"name": "agora-55-expert-agora", "state": "blocked",
		"respawnFlags": ["--permission-mode", "bypassPermissions", "-n", "agora-55-expert-agora", "--remote-control", "--model", "claude-sonnet-5-5"]}`), 0o600)
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 45}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	// status, rm, --bg --resume
	if len(cli.calls) != 3 {
		t.Fatalf("ancienne entrée : %q, %d tours", cli.lines(), b.turnCount())
	}
	if got := strings.Join(withoutScope(cli.calls[2].cmd), " "); !strings.Contains(got,
		"-n agora-55-expert-agora --model claude-sonnet-5-5") || strings.Contains(got, "--remote-control") {
		t.Errorf("ancienne entrée : %s", got)
	}
	c2 := &Claude{stateDir: b.c.stateDir}
	c2.loadLaunched()
	if r := c2.byKey(bgKey); r == nil || r.Name != "agora-55-expert-agora" || !r.RemoteControl {
		t.Errorf("complément non persisté : %+v", r)
	}
}

// stoppedJob: the state the CLI keeps of a stopped job (`claude stop`), still
// listed; the simulated CLI behaves like the measured 2.1.292 — as long as this
// state exists, `--bg --resume` starts a copy under another identifier (without
// saying "copy"); `claude rm` removes it, and the same `--bg --resume` then takes
// up the conversation's job again.
func stoppedJob(t *testing.T, b *bench, cli *simulatedCLI, transcript string, rmCode int) string {
	t.Helper()
	d := filepath.Join(b.c.root, "jobs", bgJob)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "state.json"), []byte(`{"name": "Expert Agora", "state": "done",
		"respawnFlags": ["-n", "Expert Agora", "--remote-control", "--model", "claude-opus-5-5"]}`), 0o600)
	cli.response = func(cmd []string) (int, string) {
		c := withoutScope(cmd)
		switch {
		case len(c) == 3 && c[1] == "rm":
			if rmCode != 0 {
				return rmCode, "rm refusé"
			}
			os.RemoveAll(filepath.Join(b.c.root, "jobs", c[2]))
			return 0, ""
		case len(c) > 2 && c[1] == "--bg":
			if _, err := os.Stat(d); err == nil {
				return 0, "backgrounded · 8cc57ca5\n"
			}
			f, _ := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0o600)
			fmt.Fprintf(f, "{\"type\":\"user\",\"content\":%q}\n", c[len(c)-1])
			f.Close()
			return 0, "backgrounded · " + bgJob + "\n"
		}
		return 0, ""
	}
	return d
}

// `claude rm` refused ("the background service may be restarting" on Windows):
// retried, then logged, and the `--bg --resume` is NOT started (it would start a
// copy) — the failure counts.
func TestBackgroundWakeRmRefused(t *testing.T) {
	b, cli, transcript := bgBench(t)
	stoppedJob(t, b, cli, transcript, 1)
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 49}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	// each `rm` follows a `claude daemon status` (empty output here: unknown state,
	// no start).
	lines := cli.lines()
	if len(lines) != 2*rmAttempts {
		t.Fatalf("appels : %q", lines)
	}
	for i, x := range lines {
		if want := map[bool]string{true: "/x/claude daemon status", false: "/x/claude rm " + bgJob}[i%2 == 0]; x != want {
			t.Fatalf("appels : %q", lines)
		}
	}
	if !journalContains(b, "claude rm "+bgJob+" failed") || !journalContains(b, "background wake-up failed") {
		t.Errorf("rm refusé non journalisé : %q", b.journaled)
	}
	if account(b.c.pendingFolder(bgKey)) != 1 {
		t.Error("le message revient en attente")
	}
}

// the output of `claude daemon status` (CLI 2.1.325, measured on a Windows
// machine) decides between starting the service and a direct `claude rm`; a
// single retry after a refusal.
func TestServiceStateAndRetry(t *testing.T) {
	lit := "pid:     3620\r\nversion: 2.1.325\r\n\r\nbg sessions:\r\n  control.sock: reachable\r\n"
	off := "not running\r\n\r\nbg sessions:\r\n  control.sock: unreachable (connect ENOENT \\\\.\\pipe\\cc-daemon-*-control)\r\n"
	for _, c := range []struct {
		name string
		out  string
		err  error
		want serviceStatus
	}{
		{"allumé", lit, nil, serviceReachable},
		{"éteint (unreachable n'est pas reachable)", off, nil, stoppedService},
		{"sous-commande inconnue : stdout vide", "", nil, unknownService},
		{"autre sortie", "something else\n", nil, unknownService},
		{"not running ailleurs qu'en tête", "pid: 1\nnot running\n", nil, unknownService},
		{"commande en échec", off, fmt.Errorf("délai"), unknownService},
	} {
		if got := readServiceState(c.out, c.err); got != c.want {
			t.Errorf("%s : %v, attendu %v", c.name, got, c.want)
		}
	}
	if !retryRm(0) || retryRm(1) {
		t.Error("un seul nouvel essai après un rm refusé")
	}
}

// Negative proof: a live process carries the key, the job state exists — never
// `claude rm`, nothing is started.
func TestWakeLiveConversationNeverRm(t *testing.T) {
	b, cli, transcript := bgBench(t)
	d := stoppedJob(t, b, cli, transcript, 0)
	sessions := filepath.Join(b.c.root, "sessions")
	os.MkdirAll(sessions, 0o700)
	os.WriteFile(filepath.Join(sessions, "4242.json"),
		[]byte(`{"pid": 4242, "sessionId": "`+bgKey+`", "procStart": "1"}`), 0o600)
	b.m.put(4242, true)
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "ancienne.sock"))
	if err := l.Deliver("un message pour la session", map[string]any{"id": 51}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if _, err := os.Stat(d); err != nil || len(cli.calls) != 0 {
		t.Errorf("conversation vivante : %q, état du job %v", cli.lines(), err)
	}
}

// Start: the command starts in a scope, and the table keeps what is needed to
// wake in the background (name, Remote Control, model).
func TestLaunchOutsideService(t *testing.T) {
	b := newBench(t)
	trialCheckedRepo(b.c)
	cli := &simulatedCLI{}
	b.c.runCmd = cli.execute
	b.c.offService = simulatedScope
	writeConfig(t, configBefore) // throwaway: temporary HOME
	os.MkdirAll(filepath.Join(b.c.root, "sessions"), 0o700)
	os.WriteFile(filepath.Join(b.c.root, "sessions", "4343.json"), []byte(`{"bridgeSessionId": "br_1"}`), 0o600)
	cli.response = func(cmd []string) (int, string) {
		if c := withoutScope(cmd); len(c) > 1 && c[1] == "agents" {
			return 0, `[{"id": "` + bgJob + `", "sessionId": "` + bgKey + `", "pid": 4343}]`
		}
		return 0, "backgrounded · " + bgJob
	}
	folder := t.TempDir()
	s, err := b.c.Launch(contract.Launch{Folder: folder, Permission: "bypassPermissions", Name: "agora-9-x",
		RemoteControl: true, Model: "claude-opus-5-5", Instruction: "bonjour", Binary: "/x/claude"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Job != bgJob || s.SessionKey != bgKey || s.URL != "https://claude.ai/code/br_1" {
		t.Errorf("session lancée : %+v", s)
	}
	cmd := cli.calls[0].cmd
	if cmd[0] != "scope" || !strings.HasPrefix(cmd[1], "agora-claude-") || withoutScope(cmd)[1] != "--bg" {
		t.Errorf("lancement hors scope : %q", cmd)
	}
	b.c.lmu.Lock()
	r := b.c.byKey(bgKey)
	b.c.lmu.Unlock()
	if r == nil || r.Name != "agora-9-x" || !r.RemoteControl || r.Model != "claude-opus-5-5" {
		t.Errorf("table : %+v", r)
	}
}

func journalContains(b *bench, s string) bool { return countJournal(b, s) > 0 }

func countJournal(b *bench, s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, l := range b.journaled {
		if strings.Contains(l, s) {
			n++
		}
	}
	return n
}

// The log sums up the cause of a failed wake-up.
func TestFailedWakeIsSummedUpInTheLog(t *testing.T) {
	const words = "the blue notebook"
	b, cli, _ := bgBench(t)
	cli.response = func(cmd []string) (int, string) {
		if c := withoutScope(cmd); c[1] == "--bg" {
			return 1, "rate limit exceeded: " + words
		}
		return 0, ""
	}
	l := b.delivery(bgKey, filepath.Join(t.TempDir(), "gone.sock"))
	if err := l.Deliver("a message", map[string]any{"id": 41}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if !journalContains(b, "quota or rate limit") || journalContains(b, words) {
		t.Errorf("journal %q", b.journaled)
	}
}
