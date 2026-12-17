package dsh

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

// fakeMachine: embeds the interface, overrides what the adapter touches.
type fakeMachine struct {
	contract.Machine
	mu   sync.Mutex
	live map[int]bool
}

func (m *fakeMachine) Name() string { return "linux" }
func (m *fakeMachine) ProcessAlive(pid int, _ string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[pid], nil
}
func (m *fakeMachine) ProcessStart(int) (string, error) { return "1", nil }

// fakeTurn: a finished turn whose output is a recorded fixture.
type fakeTurn struct {
	output string
	errs   string
	done   chan struct{}
}

func newFakeTurn(output string) *fakeTurn {
	ch := make(chan struct{})
	close(ch)
	return &fakeTurn{output: output, done: ch}
}

func (t *fakeTurn) Finished() <-chan struct{}          { return t.done }
func (t *fakeTurn) Result() (string, error)            { return t.output, nil }
func (t *fakeTurn) Errors() string                     { return t.errs }
func (t *fakeTurn) Active() bool                       { return false }
func (t *fakeTurn) Stop() error                        { return nil }
func (t *fakeTurn) Fingerprint() (int, string, string) { return 0, "", "" }

// newTestAgent: an adapter on temp dirs, with a fake machine, a fake turn
// starter and a fake dsh home. The Agent is built through its embedded core
// (the shared fields), then the dsh hooks.
func newTestAgent(t *testing.T) (*Agent, *fakeMachine) {
	t.Helper()
	d := t.TempDir()
	m := &fakeMachine{live: map[int]bool{}}
	a := &Agent{
		Core:       turnspine.NewCore[*conversation](Tool, m, pyjson.New(), func(string) {}),
		homeDir:    filepath.Join(d, "dsh-home"),
		patchesDir: filepath.Join(d, "dsh-patches"),
	}
	a.wire()
	a.Goos = "linux"
	a.Home = d
	a.TurnsFolder = filepath.Join(d, "dsh-tours")
	a.FileState = filepath.Join(d, "dsh.json")
	a.FollowStep = time.Millisecond
	a.KeyRe = KeyRe
	a.Discarded = discardedEnv
	a.Wrap = wrapCommand
	bin := filepath.Join(d, "dsh")
	// placeholder only: the tests fake the launch, nothing ever executes it
	if err := os.WriteFile(bin, []byte("fake dsh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(cwd string) string {
		if strings.HasPrefix(cwd, filepath.Join(d, "repo")) {
			return filepath.Join(d, "repo")
		}
		return ""
	}
	a.WorkRoot = a.GitRoot
	a.LaunchFile = func(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
		if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(output, []byte(loadFixture(t, "turn_success.jsonl")), 0o600); err != nil {
			return nil, err
		}
		return newFakeTurn(loadFixture(t, "turn_success.jsonl")), nil
	}
	a.OffService = nil
	a.versionOf = func(binary string, env []string) string { return "0.3.0-rc.3" }
	a.nodeVersion = func(env []string) string { return "v22.20.0" }
	a.Declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 7, Code: "abc", Welcome: "bienvenue", Served: true, Wakeup: "réveil"}, nil
	}
	a.Trust = func(folder string) bool { return true }
	a.Checked = func(repo string) bool { return true }
	return a, m
}

// testConv: a conversation as the tests build them (the embedded record armed).
func testConv(key, folder string) *conversation {
	return &conversation{Record: turnspine.NewRecord(key, key, folder, "", "", "")}
}

func TestDetectInstallationNoBinary(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.Candidates = func() []string { return nil }
	if inst, err := a.DetectInstallation(); inst != nil || err != nil {
		t.Fatalf("no dsh: %v %v", inst, err)
	}
	if a.LaunchCondition(nil) == "" {
		t.Fatal("LaunchCondition must say dsh is missing")
	}
}

func TestLocalSessionAndPersist(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	key := "dsh-1766000000-1"
	a.retain(testConv(key, "/repo"))
	s, no := a.LocalSession(contract.SessionRef{SessionKey: key})
	if no != nil || s == nil || s.Tool != Tool || s.Key != key {
		t.Fatalf("local session: %v %v", s, no)
	}
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: "nope"}); no == nil {
		t.Fatal("bad key must be refused")
	}
	// persisted and reloaded
	a2, _ := newTestAgent(t)
	a2.FileState = a.FileState
	a2.load()
	if a2.Convs[key] == nil {
		t.Fatal("conversation not reloaded from the state file")
	}
}

// seedDshSession: writes a dsh session directory + projection for `id` under
// the agent's dsh home, as dsh writes them at startup.
func seedDshSession(t *testing.T, a *Agent, cwd, id string) {
	t.Helper()
	dir := SessionDirFor(a.homeDir, cwd, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.v4.jsonl.zstd"), []byte("zstd"), 0o600); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(a.homeDir, "storages", "session_projcache", "sessions")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, encodeSegment(id)+".json"), []byte(loadFixture(t, "projection.json")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The three first-turn cases (kill-tested on dsh), each with its test:
//  1. the session line is in the output AND the session is on disk → the id
//     is adopted, a failed first turn is resumable (TurnFailed, not GaveUp);
//  2. the session line is in the output but nothing is on disk → given up;
//  3. no session line (process died before the first event) → given up, no
//     id adopted, nothing on disk.
func TestFirstTurnFailedSessionOnDisk(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-1"
	id := "session-66666666-7777-4888-8999-000000000000"
	seedDshSession(t, a, filepath.Join(t.TempDir(), "repo"), id) // any cwd: durability is what counts here
	// the conversation's folder is the repo the fake gitRoot knows
	repo := filepath.Join(a.Home, "repo")
	c := testConv(key, repo)
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 {
		t.Fatalf("one turn result expected: %+v", results)
	}
	tr := results[0]
	if tr.GaveUp || !tr.First || tr.Key != key {
		t.Fatalf("session on disk: want TurnFailed (first, resumable): %+v", tr)
	}
	if c.SessionID != id {
		t.Fatalf("session id not adopted from the first session event: %q", c.SessionID)
	}
}

func TestFirstTurnFailedSessionLineButNothingOnDisk(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-2"
	c := testConv(key, filepath.Join(a.Home, "repo"))
	a.retain(c)
	// 429 output carries the session line, but no session dir / projection
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 || !results[0].GaveUp || !results[0].First {
		t.Fatalf("no session on disk: want TurnGaveUp (first): %+v", results)
	}
	if c.SessionID != "session-66666666-7777-4888-8999-000000000000" {
		t.Fatalf("the id is still adopted from the event: %q", c.SessionID)
	}
}

func TestFirstTurnFailedNoSessionEvent(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-3"
	c := testConv(key, filepath.Join(a.Home, "repo"))
	a.retain(c)
	// killed before the first event: empty output, nothing on disk
	a.renderFirstTurn(c, "", nil, "", time.Now())
	if len(results) != 1 || !results[0].GaveUp || !results[0].First {
		t.Fatalf("no session event: want TurnGaveUp (first): %+v", results)
	}
	if c.SessionID != "" {
		t.Fatalf("no id must be adopted without the session event: %q", c.SessionID)
	}
}

func TestFirstTurnSuccessAdoptsIdAndReadsProjection(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "dsh-1766000000-4"
	id := "session-11111111-2222-4333-8444-555555555555"
	repo := filepath.Join(a.Home, "repo")
	seedDshSession(t, a, repo, id)
	c := testConv(key, repo)
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_success.jsonl"), nil, "", time.Now())
	if len(results) != 0 {
		t.Fatalf("a successful first turn reports no failure: %+v", results)
	}
	if c.SessionID != id {
		t.Fatalf("session id not adopted: %q", c.SessionID)
	}
	if c.TurnModel != "deepseek-official/qwen4-35b-a3b" {
		t.Fatalf("model from the projection: %q", c.TurnModel)
	}
	if c.Tokens == nil || c.Tokens.Input != 2031 || c.Tokens.CacheRead != 3840 || c.Tokens.Context != 6157 || c.Tokens.Window != 1000000 {
		t.Fatalf("tokens/context from the projection: %+v", c.Tokens)
	}
}

func TestNodeGuardRefusesSilentNode(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.versionOf = func(binary string, env []string) string { return "" } // silent no-op
	a.nodeVersion = func(env []string) string { return "v20.20.2" }
	bin := filepath.Join(a.Home, "dsh")
	err := a.nodeGuard(bin, []string{"PATH=/usr/bin"})
	if err == nil {
		t.Fatal("expected refusal when dsh prints no version")
	}
	if !strings.Contains(err.Error(), "too old") || !strings.Contains(err.Error(), "v20.20.2") {
		t.Fatalf("the reason must name the Node version: %v", err)
	}
	// a healthy runtime passes
	a.versionOf = func(binary string, env []string) string { return "0.3.0-rc.3" }
	if err := a.nodeGuard(bin, nil); err != nil {
		t.Fatalf("healthy node must pass: %v", err)
	}
}

// argvValue: the argument after flag in argv, "" when absent.
func argvValue(argv []string, flag string) string {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag {
			return argv[i+1]
		}
	}
	return ""
}

// assertLocalPatch: the patch routes deepseek-official at qwen4-35b-a3b —
// the endpoint's id appears nowhere in it.
func assertLocalPatch(t *testing.T, path string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, "provider: deepseek-official") || !strings.Contains(s, "model: qwen4-35b-a3b") {
		t.Fatalf("patch must be deepseek-official/qwen4-35b-a3b: %q", s)
	}
	if strings.Contains(s, "turbine") {
		t.Fatalf("the endpoint's id must not appear in the patch: %q", s)
	}
}

// A local subscription (provider "local", model "<endpoint-id>/<model>"):
// the first turn (Launch) and the next ones — prepareTurn, after a connector
// restart too, the record alone remembering the subscription — always take
// the local route: the deepseek-official route pointed at the endpoint by
// DEEPSEEK_BASE_URL, never the paid DeepSeek address, whatever the model's
// prefix.
func TestLocalSubscriptionLaunchAndNextTurnAfterRestart(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	// the local endpoint's address comes from the machine configuration — it
	// survives a restart, a spawn's env would not
	a.Conf = pyjson.O("env", pyjson.O(
		"DEEPSEEK_BASE_URL", "http://127.0.0.1:8080/v1",
		"DEEPSEEK_API_KEY", "local-key",
	))
	repo := filepath.Join(a.Home, "repo")
	var firstArgv []string
	orig := a.LaunchFile
	a.LaunchFile = func(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
		if firstArgv == nil {
			firstArgv = append([]string(nil), argv...)
		}
		return orig(argv, folder, env, output, errs)
	}
	launched, err := a.Launch(contract.Launch{
		Folder:      repo,
		Provider:    "local",
		Model:       "turbine/qwen4-35b-a3b",
		Instruction: "dis bonjour",
	})
	if err != nil {
		t.Fatalf("a local subscription must not be refused: %v", err)
	}
	key := launched.SessionKey
	a.Mu.Lock()
	c := a.Convs[key]
	a.Mu.Unlock()
	if c == nil {
		t.Fatal("launched conversation missing")
	}
	select {
	case <-c.FirstDone:
	case <-time.After(5 * time.Second): // safety net only
		t.Fatal("first turn did not conclude")
	}
	// first turn: the patch routes deepseek-official at the model without the
	// endpoint's id — no "turbine" in the patch, no NO_ADAPTER
	patch := argvValue(firstArgv, "--patch")
	if patch == "" {
		t.Fatalf("first turn argv has no --patch: %v", firstArgv)
	}
	assertLocalPatch(t, patch)

	// connector restart: a fresh agent on the same state file. The account
	// provider is NOT re-wired on purpose — the conversation's record alone
	// must remember the local subscription.
	a2, _ := newTestAgent(t)
	a2.FileState = a.FileState
	a2.Conf = a.Conf
	a2.Home = a.Home
	a2.GitRoot = a.GitRoot
	a2.WorkRoot = a.WorkRoot
	a2.patchesDir = filepath.Join(t.TempDir(), "patches")
	a2.load()
	a2.Mu.Lock()
	c2 := a2.Convs[key]
	a2.Mu.Unlock()
	if c2 == nil {
		t.Fatal("conversation not reloaded from the state file")
	}
	if got := c2.SpineProvider(); got != "local" {
		t.Fatalf("the record must keep the launch provider after a restart: %q", got)
	}
	prep, outcome, ok := a2.prepareTurn(key, []turnspine.Entry{{ID: "m2", Thread: "4941", Text: "suite"}})
	if !ok {
		t.Fatalf("next turn after restart refused: outcome %d", outcome)
	}
	// the local route: the endpoint's address is kept in the turn env,
	// never stripped toward the paid API
	if envValue(prep.Env, "DEEPSEEK_BASE_URL") == "" {
		t.Fatalf("DEEPSEEK_BASE_URL stripped from the turn env: %v", prep.Env)
	}
	// the next turn's patch is the local route too, and resumes the session
	patch = argvValue(prep.Argv, "--patch")
	if patch == "" {
		t.Fatalf("next turn argv has no --patch: %v", prep.Argv)
	}
	assertLocalPatch(t, patch)
	if got := argvValue(prep.Argv, "--session-id"); got == "" || got != c2.SessionID {
		t.Fatalf("next turn must resume the dsh session %q: %v", c2.SessionID, prep.Argv)
	}
}
