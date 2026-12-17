package dsh

import (
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

// The hole read on #951: RunBatch launched with a freshly built turnEnv, not
// with the guardEnv planTurn had just checked — from the second turn on, a
// deepseek-official account got the local address back, key sent there.
// The launch must run with the checked environment, for every account.
// Second turn (the dsh session id is known), both accounts.
func TestRunBatchSecondTurnRunsTheCheckedEnv(t *testing.T) {
	t.Parallel()
	id := "session-11111111-2222-4333-8444-555555555555"

	run := func(t *testing.T, account string) ([]string, []string) {
		t.Helper()
		a, _ := newTestAgent(t)
		a.WireAccountProvider(account)
		confEnv := pyjson.New()
		confEnv.Set("DEEPSEEK_BASE_URL", "http://local-endpoint/v1")
		confEnv.Set("DEEPSEEK_API_KEY", "set")
		a.conf.Set("env", confEnv)
		key := "dsh-1766000000-21"
		repo := filepath.Join(a.home, "repo")
		a.retain(&conversation{Key: key, Job: key, Folder: repo, SessionID: id, firstDone: make(chan struct{})})
		var gotArgv, gotEnv []string
		a.launchFile = func(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
			gotArgv = append([]string(nil), argv...)
			gotEnv = append([]string(nil), env...)
			return newFakeTurn(loadFixture(t, "turn_resume.jsonl")), nil
		}
		if got := a.RunBatch(key, []turnspine.Entry{{ID: "m1", Thread: "4944", Text: "hello"}}); got != turnspine.TurnEntered {
			t.Fatalf("account %s: RunBatch = %d, want TurnEntered", account, got)
		}
		return gotArgv, gotEnv
	}

	// the second turn resumes the session (--session-id) for both accounts
	argv, env := run(t, "local")
	if !strings.Contains(strings.Join(argv, " "), "--session-id "+id) {
		t.Fatalf("local: the second turn must resume with --session-id %s: %v", id, argv)
	}
	// local keeps the local address in the environment that RUNS
	if envValue(env, "DEEPSEEK_BASE_URL") != "http://local-endpoint/v1" {
		t.Fatalf("local: the checked env (local address kept) is what must run: %v", env)
	}

	argv, env = run(t, "deepseek-official")
	if !strings.Contains(strings.Join(argv, " "), "--session-id "+id) {
		t.Fatalf("deepseek-official: the second turn must resume with --session-id %s: %v", id, argv)
	}
	// deepseek-official: the local address is stripped from the env that RUNS
	// (its key goes to the DeepSeek API, never to the local endpoint)
	if envValue(env, "DEEPSEEK_BASE_URL") != "" {
		t.Fatalf("deepseek-official: DEEPSEEK_BASE_URL must not reach the launched process: %v", env)
	}
	if envValue(env, "DEEPSEEK_API_KEY") == "" {
		t.Fatalf("deepseek-official: its own key must stay in the launch env: %v", env)
	}
}
