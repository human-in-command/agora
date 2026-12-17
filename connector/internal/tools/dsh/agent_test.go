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
