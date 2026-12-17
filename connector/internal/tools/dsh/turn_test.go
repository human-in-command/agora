package dsh

import (
	"os"
	"strings"
	"testing"
	"time"
)

func loadFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDshCommand(t *testing.T) {
	t.Parallel()
	// first turn: no --session-id; the launcher --patch comes right after the
	// profile name, before the app's own flags
	argv, err := DshCommand("linux", "/usr/local/bin/dsh", Turn{
		Invite: "hello", Folder: "/repo", Patch: "/state/dsh-patches/dsh-1-1.yml",
		Args: []string{"--verbose", "--session-id", "other", "--json"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "/usr/local/bin/dsh headless --patch /state/dsh-patches/dsh-1-1.yml " +
		"--json --permission-mode workspace-write --verbose hello"
	if got := strings.Join(argv, " "); got != want {
		t.Fatalf("argv:\n got %s\nwant %s", got, want)
	}

	// a later turn resumes with --session-id
	argv, err = DshCommand("linux", "dsh", Turn{
		Invite: "again", Folder: "/repo", SessionID: "session-11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	want = "dsh headless --json --permission-mode workspace-write " +
		"--session-id session-11111111-2222-4333-8444-555555555555 again"
	if got := strings.Join(argv, " "); got != want {
		t.Fatalf("argv:\n got %s\nwant %s", got, want)
	}

	// a prompt starting with `-` is never parsed as an option
	argv, err = DshCommand("linux", "dsh", Turn{Invite: "-rm something", Folder: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Join(argv, " "), "Instruction: -rm something") {
		t.Fatalf("dangerous prompt not neutralized: %v", argv)
	}

	// unreadable session id / oversized prompt are refused
	if _, err := DshCommand("linux", "dsh", Turn{Invite: "x", Folder: "/repo", SessionID: "../evil"}); err == nil {
		t.Fatal("expected refusal for bad session id")
	}
	big := strings.Repeat("a", 120_001)
	if _, err := DshCommand("linux", "dsh", Turn{Invite: big, Folder: "/repo"}); err == nil {
		t.Fatal("expected refusal for oversized prompt")
	}
}

func TestParseEventsSuccess(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_success.jsonl"))
	if r.Session != "session-11111111-2222-4333-8444-555555555555" || r.Cwd != "/repo" {
		t.Fatalf("session header: %q %q", r.Session, r.Cwd)
	}
	if r.Text != "Tests pass." {
		t.Fatalf("text: %q", r.Text)
	}
	if r.LastTool != "bash" || r.LastPhase != "turn_end" {
		t.Fatalf("activity: tool %q phase %q", r.LastTool, r.LastPhase)
	}
	if r.Usage.InputTokens != 225 || r.Usage.OutputTokens != 60 ||
		r.Usage.CacheReadTokens != 1280 || r.Usage.CacheWriteTokens != 12 || r.Usage.TotalTokens != 1577 {
		t.Fatalf("usage: %+v", r.Usage)
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Err: %v", err)
	}
	if r.RateLimited() {
		t.Fatal("a completed turn is not rate-limited")
	}
}

func TestParseEvents429Final(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_429_final.jsonl"))
	if err := r.Err(); err == nil {
		t.Fatal("expected an error")
	}
	if !r.RateLimited() {
		t.Fatal("expected RateLimited (structured status 429)")
	}
	if r.ErrStatus != 429 || r.ErrCode != "RATE_LIMIT" {
		t.Fatalf("structured error: status %d code %q", r.ErrStatus, r.ErrCode)
	}
	w, resume, ok := r.QuotaWindow(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if !ok || w != "5h" || resume.IsZero() {
		t.Fatalf("quota window: %q %v %v", w, resume, ok)
	}
}

func TestParseEventsRateLimitedStructuredStatusOnly(t *testing.T) {
	t.Parallel()
	// structured 429 → quota refusal
	r := Result{outcome: "error", ErrStatus: 429, ErrMessage: "Rate limit reached"}
	if !r.RateLimited() {
		t.Fatal("structured 429 must be a quota refusal")
	}
	// structured non-429: the prose does not speak
	r = Result{outcome: "error", ErrStatus: 500, ErrMessage: "429 too many requests"}
	if r.RateLimited() {
		t.Fatal("a structured 500 must not be read as rate-limited because the text mentions 429")
	}
	// no structured status: plain error, never a quota guessed from prose
	r = Result{outcome: "error", ErrMessage: "Too many requests (HTTP 429)"}
	if r.RateLimited() {
		t.Fatal("without a structured status the failure is a plain error")
	}
}

func TestParseEventsUnknownSession(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_unknown_session.jsonl"))
	if err := r.Err(); err == nil {
		t.Fatal("expected an error for an unknown --session-id")
	}
	if r.Session != "" {
		t.Fatalf("no session event expected, got %q", r.Session)
	}
}

// A Node too old for dsh makes it stop without a word: empty output is an
// error, not a success.
func TestParseEventsEmptyOutput(t *testing.T) {
	t.Parallel()
	r := ParseEvents("")
	if err := r.Err(); err == nil {
		t.Fatal("empty output must be an error (silent no-op), not a success")
	}
}

func TestParseEventsResumeCacheApart(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_resume.jsonl"))
	if err := r.Err(); err != nil {
		t.Fatalf("Err: %v", err)
	}
	if r.Text != "OK" {
		t.Fatalf("text: %q", r.Text)
	}
	// cache read is separate from input on a resumed session
	if r.Usage.InputTokens != 1 || r.Usage.CacheReadTokens != 6138 {
		t.Fatalf("usage: %+v", r.Usage)
	}
}

func TestNodeTooOld(t *testing.T) {
	t.Parallel()
	if !nodeTooOld("v20.20.2") {
		t.Fatal("node 20 is too old (dsh silently no-ops)")
	}
	if nodeTooOld("v22.20.0") {
		t.Fatal("node 22 runs dsh (verified)")
	}
	if nodeTooOld("v24.22.3") {
		t.Fatal("node 24 is fine")
	}
	if !nodeTooOld("") {
		t.Fatal("no node found is too old")
	}
}

func TestQuotaWindowKinds(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if mid := NextUTCMidnight(now); mid.Hour() != 0 || mid.Day() != 3 {
		t.Fatalf("next UTC midnight: %v", mid)
	}
	cases := []struct {
		msg  string
		want string
	}{
		{"monthly budget credit balance exhausted", "cycle"},
		{"daily quota exceeded", "jour"},
		{"Rate limit reached: too many requests", "5h"},
	}
	for _, c := range cases {
		r := Result{outcome: "error", ErrStatus: 429, ErrMessage: c.msg}
		w, _, ok := r.QuotaWindow(now)
		if !ok || w != c.want {
			t.Errorf("QuotaWindow(%q) = %q ok=%v, want %q", c.msg, w, ok, c.want)
		}
	}
}
