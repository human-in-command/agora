package delivery

import (
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestDeclarationBodyRemoteAndWorktreeRoot(t *testing.T) {
	// Worktree path differs from main repo root: both normalized remote and repo_root are sent.
	sig := contract.Signal{
		Tool:     "claude-code",
		Key:      "sess-wt",
		Cwd:      "/home/dev/alpha/.claude/worktrees/feat-1",
		RepoRoot: "/home/dev/alpha",
		Remote:   "https://alice:secret@forge.example.org:8443/team/alpha.git",
	}
	body := DeclarationBody(sig, "alpha", contract.System{}, false, nil)
	if got := pyjson.Str(body.Get("remote")); got != "forge.example.org/team/alpha" {
		t.Fatalf("remote = %q, want normalized without credentials/port", got)
	}
	if got := pyjson.Str(body.Get("repo_root")); got != "/home/dev/alpha" {
		t.Fatalf("repo_root = %q, want /home/dev/alpha", got)
	}

	// Pause declaration omits remote and repo_root.
	paused := DeclarationBody(sig, "alpha", contract.System{}, true, nil)
	if paused.Has("remote") || paused.Has("repo_root") {
		t.Fatalf("paused body should not carry remote/repo_root: %s", pyjson.Dumps(paused, -1))
	}

	// Main repository root equals cwd: repo_root is omitted as redundant, remote stays.
	mainSig := contract.Signal{
		Tool:     "claude-code",
		Key:      "sess-main",
		Cwd:      "/home/dev/alpha",
		RepoRoot: "/home/dev/alpha",
		Remote:   "git@forge.example.org:team/alpha.git",
	}
	mainBody := DeclarationBody(mainSig, "alpha", contract.System{}, false, nil)
	if got := pyjson.Str(mainBody.Get("remote")); got != "forge.example.org/team/alpha" {
		t.Fatalf("main remote = %q", got)
	}
	if mainBody.Has("repo_root") {
		t.Fatalf("expected repo_root omitted when equal to cwd")
	}
}

func TestDeclareRecordsBaselineAndEndCheckFiresOnce(t *testing.T) {
	var calls []recordedCall
	mergedNow := false
	headCalls := 0

	call := func(method, path string, body any, _ time.Duration, session int64) (any, error) {
		calls = append(calls, recordedCall{method, path, body, session})
		switch path {
		case "/api/v3/sessions":
			return pyjson.O("session_id", 77, "code", "nefar", "wake_mode", "push"), nil
		case "/api/v3/sessions/77/repository-end-check":
			return pyjson.O("ask", true, "question", "Does your work change what this repository does?"), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	}

	w := NewWelcome(call, fakeMachine{}, nil)
	w.Root = func(string) string { return "/home/dev/alpha" }
	w.Remote = func(string) string { return "forge.example.org/team/alpha" }
	w.Head = func(string) (string, string) {
		headCalls++
		return "main", "sha-initial"
	}
	w.Merged = func(cwd, branch, sha string) (bool, string, int) {
		if cwd != "/home/dev/alpha" || branch != "main" || sha != "sha-initial" {
			t.Fatalf("unexpected merged args: %q %q %q", cwd, branch, sha)
		}
		if !mergedNow {
			return false, "main", 0
		}
		return true, "main", 2
	}

	sig := contract.Signal{Tool: "claude-code", Key: "k-77", Cwd: "/home/dev/alpha/.claude/worktrees/lot2"}
	if _, err := w.Declare(sig, "alpha", false); err != nil {
		t.Fatalf("Declare: %v", err)
	}
	// Re-attaching must not overwrite the baseline or re-query Head.
	if _, err := w.Declare(sig, "alpha", false); err != nil {
		t.Fatalf("re-Declare: %v", err)
	}
	if headCalls != 1 {
		t.Fatalf("Head called %d times, want 1", headCalls)
	}
	declBody := pyjson.Obj(calls[0].body)
	if pyjson.Str(declBody.Get("remote")) != "forge.example.org/team/alpha" {
		t.Fatalf("declared remote = %v", declBody.Get("remote"))
	}
	if pyjson.Str(declBody.Get("repo_root")) != "/home/dev/alpha" {
		t.Fatalf("declared repo_root = %v", declBody.Get("repo_root"))
	}

	// Before merge: EndCheck makes zero HTTP calls.
	before := len(calls)
	rep := w.EndCheck(map[string]any{"key": "k-77"}, 0, false)
	if pyjson.Truthy(rep.Get("ask")) || len(calls) != before {
		t.Fatalf("before merge: rep=%s calls=%d->%d", pyjson.Dumps(rep, -1), before, len(calls))
	}

	// After merge on main: EndCheck calls repository-end-check once and returns the question.
	mergedNow = true
	rep = w.EndCheck(map[string]any{"key": "k-77"}, 0, false)
	if !pyjson.Truthy(rep.Get("ask")) || pyjson.Str(rep.Get("question")) == "" {
		t.Fatalf("after merge: rep=%s", pyjson.Dumps(rep, -1))
	}
	if len(calls) != before+1 || calls[len(calls)-1].path != "/api/v3/sessions/77/repository-end-check" {
		t.Fatalf("expected one end-check HTTP call, got %+v", calls[before:])
	}

	// Second EndCheck for the same session makes zero HTTP calls (at most once).
	afterFirst := len(calls)
	rep2 := w.EndCheck(map[string]any{"key": "k-77"}, 0, false)
	if pyjson.Truthy(rep2.Get("ask")) || len(calls) != afterFirst {
		t.Fatalf("second end-check must be a no-op: rep=%s", pyjson.Dumps(rep2, -1))
	}
}
