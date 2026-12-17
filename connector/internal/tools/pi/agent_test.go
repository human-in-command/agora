package pi

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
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
// starter and a faked Pi session file for the key it will spawn.
func newTestAgent(t *testing.T) (*Agent, *fakeMachine) {
	t.Helper()
	d := t.TempDir()
	m := &fakeMachine{live: map[int]bool{}}
	a := &Agent{
		machine:     m,
		conf:        pyjson.New(),
		goos:        "linux",
		home:        d,
		convs:       map[string]*conversation{},
		byJob:       map[string]*conversation{},
		turnsFolder: filepath.Join(d, "pi-tours"),
		sessionsDir: filepath.Join(d, "pi-sessions"),
		fileState:   filepath.Join(d, "pi.json"),
		followStep:  time.Millisecond,
		Journal:     func(string) {},
	}
	bin := filepath.Join(d, "pi")
	// placeholder only: the tests fake the launch, nothing ever executes it
	if err := os.WriteFile(bin, []byte("fake pi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.candidates = func() []string { return []string{bin} }
	a.gitRoot = func(cwd string) string {
		if strings.HasPrefix(cwd, filepath.Join(d, "repo")) {
			return filepath.Join(d, "repo")
		}
		return ""
	}
	a.workRoot = a.gitRoot
	a.launchFile = func(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
		if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
			return nil, err
		}
		// the recorded turn output lands where the connector reads it back
		if err := os.WriteFile(output, []byte(loadFixture(t, "turn_success.jsonl")), 0o600); err != nil {
			return nil, err
		}
		// like the real pi: the session file exists from the start of the
		// turn (before it is returned, so before the turn is followed)
		writeSessionAtStart(t, a, argv)
		return newFakeTurn(loadFixture(t, "turn_success.jsonl")), nil
	}
	a.offService = nil
	a.declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 7, Code: "abc", Welcome: "bienvenue", Served: true, Wakeup: "réveil"}, nil
	}
	a.trust = func(folder string) bool { return true }
	a.checked = func(repo string) bool { return true }
	a.queryModels = func(bin string, env []string) ([]verboseModel, error) {
		return ParseModelsRecord([]byte(loadFixture(t, "models_record.json")))
	}
	a.readAuth = func() map[string]bool { return map[string]bool{"openrouter": true} }
	a.getenv = func(string) string { return "" }
	return a, m
}

// writeSessionAtStart: writes the Pi session file of the turn's `--session-id`
// under the agent's session store — what the real pi does at process start,
// before any turn result can be read back.
func writeSessionAtStart(t *testing.T, a *Agent, argv []string) {
	t.Helper()
	id := ""
	for i, x := range argv {
		if x == "--session-id" && i+1 < len(argv) {
			id = argv[i+1]
		}
	}
	if id == "" {
		t.Fatal("no --session-id in the turn argv")
	}
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "2026-01-01T00_00_00_000Z_" + id + ".jsonl"
	if err := os.WriteFile(filepath.Join(a.sessionsDir, name), []byte(loadFixture(t, "session_file.jsonl")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetectInstallationNoBinary(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.candidates = func() []string { return nil }
	if inst, err := a.DetectInstallation(); inst != nil || err != nil {
		t.Fatalf("no pi: %v %v", inst, err)
	}
	if a.LaunchCondition(nil) == "" {
		t.Fatal("LaunchCondition must say pi is missing")
	}
}

func TestLocalSessionAndPersist(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.retain(&conversation{Key: "pi-1-1", Job: "pi-1-1", Folder: "/repo"})
	sid := int64(7)
	s, no := a.LocalSession(contract.SessionRef{SessionKey: "pi-1-1", SessionID: &sid})
	if no != nil || s == nil || s.Tool != "pi" || s.SessionID != 7 || !s.WithSessionID {
		t.Fatalf("LocalSession: %+v no=%v", s, no)
	}
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: "pi-2-2"}); no == nil {
		t.Fatal("unknown key must be a No")
	}
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: "garbage"}); no == nil {
		t.Fatal("unreadable key must be a No")
	}
	// the state survives a reload (connector restart)
	a2, _ := newTestAgent(t)
	a2.fileState = a.fileState
	a2.load()
	if s, no := a2.LocalSession(contract.SessionRef{SessionKey: "pi-1-1"}); no != nil || s == nil {
		t.Fatalf("after reload: %+v no=%v", s, no)
	}
}

func TestLaunchRefusals(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	repo := filepath.Join(a.home, "repo")
	// outside any git project
	if _, err := a.Launch(contract.Launch{Folder: "/nowhere", Model: "openrouter/x:free"}); err == nil ||
		!strings.Contains(err.Error(), "git project") {
		t.Fatalf("outside git: %v", err)
	}
	// repository not approved
	a.checked = nil
	if _, err := a.Launch(contract.Launch{Folder: repo, Model: "openrouter/x:free"}); err == nil ||
		!strings.Contains(err.Error(), "not approved") {
		t.Fatalf("not approved: %v", err)
	}
	a.checked = func(string) bool { return true }
	// paid model on the free openrouter account
	if _, err := a.Launch(contract.Launch{Folder: repo, Model: "openrouter/paid-model"}); err == nil {
		t.Fatal("expected refusal for a paid model on a free account")
	}
	// provider mismatch
	if _, err := a.Launch(contract.Launch{Folder: repo, Model: "local/qwen4-35b-a3b", Provider: "openrouter"}); err == nil {
		t.Fatal("expected refusal for a model outside the requested provider")
	}
}

func TestLaunchTurnAndReadings(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	// the Pi session file of the spawned key, as Pi would have written it
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	launched, err := a.Launch(contract.Launch{
		Folder:      filepath.Join(a.home, "repo"),
		Model:       "openrouter/google/gemma-4-26b-a4b-it:free",
		Reasoning:   "low",
		Instruction: "dis bonjour",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !KeyRe.MatchString(launched.SessionKey) || launched.Job != launched.SessionKey {
		t.Fatalf("launched: %+v", launched)
	}
	// the session file was written by the fake at turn start (like the real
	// pi at process start), so the follow reads it deterministically
	// wait for the first turn to be followed to its end
	a.mu.Lock()
	c := a.convs[launched.SessionKey]
	a.mu.Unlock()
	if c == nil {
		t.Fatal("launched conversation missing")
	}
	select {
	case <-c.firstDone:
	case <-time.After(5 * time.Second): // safety net only
		t.Fatal("first turn did not conclude")
	}
	s := &contract.LocalSession{Tool: Tool, Key: launched.SessionKey}
	// model: what the turn's events reported
	if m, _ := a.ReadModel(s); m != "openrouter/liquid/lfm-3-1.7b:free" {
		t.Fatalf("ReadModel: %q", m)
	}
	// tokens/context: read from the session file, never estimated
	tk, err := a.ReadTokens(s)
	if err != nil || tk == nil {
		t.Fatalf("ReadTokens: %v %v", tk, err)
	}
	if tk.Input != 2031 || tk.Output != 303 || tk.CacheRead != 3840 || !tk.WithRequests || tk.Requests != 4 {
		t.Fatalf("tokens: %+v", tk)
	}
	ctx, err := a.ReadContext(s)
	if err != nil || ctx == nil {
		t.Fatalf("ReadContext: %v %v", ctx, err)
	}
	if ctx.Used != 1544 || ctx.Nature != contract.NatureFill || ctx.Max != 262144 {
		t.Fatalf("context: %+v", ctx)
	}
	// activity: idle between turns
	act, known, err := a.ReadActivity(s)
	if err != nil || !known || act.State != contract.ActivityIdle {
		t.Fatalf("activity: %+v %v %v", act, known, err)
	}
	if _, known, _ := a.ReadTurnState(s); !known {
		t.Fatal("turn state must be known")
	}
	// terminate: no more turns
	msg, err := a.Terminate(map[string]any{"job": launched.Job, "session_key": launched.SessionKey})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "will not resume") {
		t.Fatalf("terminate: %q", msg)
	}
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: launched.SessionKey}); no == nil {
		t.Fatal("terminated conversation must be a No")
	}
}

func TestNotApplicableAndWhyNot(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	na := a.NotApplicable()
	if na["agora/session.permission.answer"] == "" || na["agora/host.sessions.list"] == "" {
		t.Fatalf("NotApplicable: %v", na)
	}
	wn := a.WhyNot()
	if wn["agora/session.compact.trigger"] == "" {
		t.Fatalf("WhyNot: %v", wn)
	}
	if _, ok := any(a).(contract.Compacts); ok {
		t.Fatal("pi holds no compact trigger")
	}
}

func TestGaps(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	gaps := a.Gaps()
	if len(gaps) == 0 || gaps[0].When != contract.GapLaunched {
		t.Fatalf("gaps: %+v", gaps)
	}
}
