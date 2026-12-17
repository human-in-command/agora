package pi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// seedSessionFile: writes a Pi session file for `key` in the agent's session
// store, as Pi writes it before a turn can fail.
func seedSessionFile(t *testing.T, a *Agent, key string) {
	t.Helper()
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "2026-01-01T00_00_00_000Z_" + key + ".jsonl"
	if err := os.WriteFile(filepath.Join(a.sessionsDir, name), []byte(loadFixture(t, "session_file.jsonl")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A failed first turn with a session file is TurnFailed, not TurnGaveUp:
// the session id is ours, the next message resumes the session.
func TestFirstTurnFailedSessionFilePresent(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "pi-1766000000-1"
	seedSessionFile(t, a, key)
	c := testConv(key, "/repo")
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 {
		t.Fatalf("one turn result expected: %+v", results)
	}
	tr := results[0]
	if tr.GaveUp || !tr.First || tr.Key != key || tr.Cause == "" {
		t.Fatalf("file present: want TurnFailed (first, another attempt can come): %+v", tr)
	}
}

// Without a session file there is nothing to resume: the turn is given up.
func TestFirstTurnFailedNoSessionFile(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	key := "pi-1766000000-2"
	if err := os.MkdirAll(a.sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := testConv(key, "/repo")
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 || !results[0].GaveUp || !results[0].First || results[0].Key != key {
		t.Fatalf("no file: want TurnGaveUp (first): %+v", results)
	}
}

// A 429 on the first turn: reported as a quota window AND failed, not given
// up — the brief is in the session file, another attempt can come.
func TestFirstTurn429KeepsTheBrief(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	var results []contract.TurnResult
	a.OnTurn(func(tr contract.TurnResult) { results = append(results, tr) })
	type plan struct {
		provider, window string
	}
	plans := make(chan plan, 1)
	a.OnPlanExhausted(func(provider, window string, _ time.Time, _ string) {
		plans <- plan{provider, window}
	})
	a.WireAccountProvider("openrouter")
	key := "pi-1766000000-3"
	seedSessionFile(t, a, key)
	c := testConv(key, "/repo")
	a.retain(c)
	a.renderFirstTurn(c, loadFixture(t, "turn_429_final.jsonl"), nil, "", time.Now())
	if len(results) != 1 || results[0].GaveUp {
		t.Fatalf("a 429 first turn must not be given up (the brief is in the session file): %+v", results)
	}
	select {
	case p := <-plans:
		if p.provider != "openrouter" || p.window == "" {
			t.Fatalf("plan reported: %+v", p)
		}
	case <-time.After(5 * time.Second): // safety net only
		t.Fatal("the 429 was not reported as a quota window")
	}
}

// hasArgvPair: whether argv carries flag followed by want.
func hasArgvPair(argv []string, flag, want string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag && argv[i+1] == want {
			return true
		}
	}
	return false
}

// A local subscription (provider "local", model "<endpoint-id>/<model>"):
// Pi must not refuse it — the prefix is the endpoint's id, not a provider
// name — and the credential is checked on that id. First turn (Launch) and
// next turn (prepareTurn) both carry the model as-is.
func TestLocalSubscriptionLaunchAndNextTurn(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	// the local endpoint's key is in Pi's own models.json: the credential is
	// read on the endpoint's id (the model's prefix)
	a.readAuth = func() map[string]bool { return map[string]bool{"turbine": true} }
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
	a.Mu.Lock()
	c := a.Convs[launched.SessionKey]
	a.Mu.Unlock()
	if c == nil {
		t.Fatal("launched conversation missing")
	}
	if got := c.SpineProvider(); got != "local" {
		t.Fatalf("the record keeps the launch provider: %q", got)
	}
	select {
	case <-c.FirstDone:
	case <-time.After(5 * time.Second): // safety net only
		t.Fatal("first turn did not conclude")
	}
	// first turn: the model goes to pi as-is (its own models.json knows the
	// endpoint's id as a provider)
	if !hasArgvPair(firstArgv, "--model", "turbine/qwen4-35b-a3b") {
		t.Fatalf("first turn argv has no --model turbine/qwen4-35b-a3b: %v", firstArgv)
	}
	// next turn: same model, resumed session
	prep, outcome, ok := a.prepareTurn(launched.SessionKey, []turnspine.Entry{{ID: "m1", Thread: "4941", Text: "salut"}})
	if !ok {
		t.Fatalf("next turn refused: outcome %d", outcome)
	}
	if !hasArgvPair(prep.Argv, "--model", "turbine/qwen4-35b-a3b") {
		t.Fatalf("next turn argv has no --model turbine/qwen4-35b-a3b: %v", prep.Argv)
	}
	if !hasArgvPair(prep.Argv, "--session-id", launched.SessionKey) {
		t.Fatalf("next turn argv has no --session-id: %v", prep.Argv)
	}
}
