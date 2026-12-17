package pi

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

func TestPiCommand(t *testing.T) {
	t.Parallel()
	turn := Turn{
		Invite:     "hello",
		Folder:     "/repo",
		SessionID:  "pi-1766000000-1",
		SessionDir: "/state/pi-sessions",
		Args:       []string{"--mode", "rpc", "--verbose", "--session-id", "other"},
		Model:      "openrouter/google/gemma-4-26b-a4b-it:free",
		Thinking:   "medium",
	}
	argv, err := PiCommand("linux", "/usr/local/bin/pi", turn)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(argv, " ")
	want := "/usr/local/bin/pi --mode json --no-approve --session-dir /state/pi-sessions " +
		"--session-id pi-1766000000-1 --model openrouter/google/gemma-4-26b-a4b-it:free --thinking medium " +
		"-- hello" // --verbose and the other placed options are stripped from the extra args
	if got != want {
		t.Fatalf("argv:\n got %s\nwant %s", got, want)
	}

	// a prompt starting with `-` is never parsed as an option
	argv, err = PiCommand("linux", "pi", Turn{Invite: "-rm something", SessionID: "pi-1-1", SessionDir: "/s"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Join(argv, " "), "-- Instruction: -rm something") {
		t.Fatalf("dangerous prompt not neutralized: %v", argv)
	}

	// unreadable session id / model / thinking / oversized prompt are refused
	if _, err := PiCommand("linux", "pi", Turn{Invite: "x", SessionID: "../evil", SessionDir: "/s"}); err == nil {
		t.Fatal("expected refusal for bad session id")
	}
	if _, err := PiCommand("linux", "pi", Turn{Invite: "x", SessionID: "pi-1-1", SessionDir: "/s",
		Model: "openrouter/paid-model"}); err == nil {
		t.Fatal("expected refusal: paid OpenRouter model on a free account")
	}
	if _, err := PiCommand("linux", "pi", Turn{Invite: "x", SessionID: "pi-1-1", SessionDir: "/s", Thinking: "ultra"}); err == nil {
		t.Fatal("expected refusal for unknown thinking level")
	}
	big := strings.Repeat("a", maxPrompt("linux")+1)
	if _, err := PiCommand("linux", "pi", Turn{Invite: big, SessionID: "pi-1-1", SessionDir: "/s"}); err == nil {
		t.Fatal("expected refusal for oversized prompt")
	}
}

func TestParseEventsSuccess(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_success.jsonl"))
	if r.Session != "odea-test-1" || r.Cwd != "/repo" {
		t.Fatalf("session header: %q %q", r.Session, r.Cwd)
	}
	if r.Model != "openrouter/liquid/lfm-3-1.7b:free" || r.Provider != "openrouter" {
		t.Fatalf("model: %q / %q", r.Model, r.Provider)
	}
	if r.Text != "SINGLE-ARG-MODEL" {
		t.Fatalf("text: %q", r.Text)
	}
	// the turn's first attempt was a 429, recovered by retry: the turn is a
	// success (last outcome wins)
	if err := r.Err(); err != nil {
		t.Fatalf("Err: %v", err)
	}
	if r.Usage.Input != 1366 || r.Usage.Output != 60 || r.Usage.Total != 1426 || r.Requests != 1 {
		t.Fatalf("usage: %+v requests=%d", r.Usage, r.Requests)
	}
}

func TestParseEventsResumeCacheApart(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_resume.jsonl"))
	if err := r.Err(); err != nil {
		t.Fatalf("Err: %v", err)
	}
	if r.Text != "ONESHOT-RESUME" {
		t.Fatalf("text: %q", r.Text)
	}
	// recorded on a resumed session: cached tokens are NOT inside input
	if r.Usage.Input != 225 || r.Usage.CacheRead != 1280 || r.Usage.Total != 1544 {
		t.Fatalf("usage: %+v", r.Usage)
	}
	if r.Usage.Input+r.Usage.CacheRead == 0 || r.Usage.Input >= r.Usage.Total {
		t.Fatalf("input must stay below the total (cache read apart): %+v", r.Usage)
	}
}

func TestParseEvents429Final(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_429_final.jsonl"))
	if err := r.Err(); err == nil {
		t.Fatal("expected an error")
	}
	if !r.RateLimited() {
		t.Fatal("expected RateLimited")
	}
	if r.ErrStatus != 429 {
		t.Fatalf("structured code: %d (want 429, read from the output, not the text)", r.ErrStatus)
	}
	w, resume, ok := r.QuotaWindow(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if !ok || w != "5h" || resume.IsZero() {
		t.Fatalf("quota window: %q %v %v", w, resume, ok)
	}
}

func TestParseEvents429RecoveredByRetry(t *testing.T) {
	t.Parallel()
	r := ParseEvents(loadFixture(t, "turn_429_retry_then_success.jsonl"))
	if err := r.Err(); err != nil {
		t.Fatalf("a 429 recovered by a retry is a success: %v", err)
	}
	if r.Text != "OK-PI-TEST" || r.Requests != 1 {
		t.Fatalf("text %q requests %d", r.Text, r.Requests)
	}
	if r.RateLimited() {
		t.Fatal("recovered turn must not be reported as rate-limited")
	}
}

func TestStructuredCode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want int
	}{
		{`429: {"message":"Provider returned error","code":429}`, 429},
		{`{"error":{"code":"402"}}`, 402},
		{"no code here", 0},
		{"", 0},
	}
	for _, c := range cases {
		if got := structuredCode(c.in); got != c.want {
			t.Errorf("structuredCode(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestRateLimitedStructuredCodeOnly(t *testing.T) {
	t.Parallel()
	// structured 429: quota refusal
	r := Result{outcome: "error", ErrStatus: 429, ErrMessage: "429: {...}"}
	if !r.RateLimited() {
		t.Fatal("structured 429 must be a quota refusal")
	}
	// structured code present and not 429: the text does not speak
	r = Result{outcome: "error", ErrStatus: 500, ErrMessage: "429 too many requests"}
	if r.RateLimited() {
		t.Fatal("a structured 500 must not be read as rate-limited because the text mentions 429")
	}
	// NO structured code: a plain error, never a quota guessed from prose
	r = Result{outcome: "error", ErrMessage: "Too many requests (HTTP 429)"}
	if r.RateLimited() {
		t.Fatal("without a structured code the failure is a plain error, not a quota")
	}
	// recovered turn: not a refusal at all
	r = Result{outcome: "ok", ErrStatus: 429, ErrMessage: "429: {...}"}
	if r.RateLimited() {
		t.Fatal("a recovered turn is not a refusal")
	}
}

func TestQuotaWindowKinds(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	mid := NextUTCMidnight(now)
	if mid.Hour() != 0 || mid.Day() != 3 {
		t.Fatalf("next UTC midnight: %v", mid)
	}
	cases := []struct {
		msg  string
		want string
	}{
		{"429 monthly budget credit balance exhausted", "cycle"},
		{"daily quota exceeded", "jour"},
		{"429 temporarily rate-limited upstream", "5h"},
	}
	for _, c := range cases {
		r := Result{outcome: "error", ErrStatus: 429, ErrMessage: c.msg}
		w, _, ok := r.QuotaWindow(now)
		if !ok || w != c.want {
			t.Errorf("QuotaWindow(%q) = %q ok=%v, want %q", c.msg, w, ok, c.want)
		}
	}
}

func TestParseSessionFile(t *testing.T) {
	t.Parallel()
	info := ParseSessionFile([]byte(loadFixture(t, "session_file.jsonl")))
	if info.ID != "33333333-3333-4333-8333-333333333333" || info.Cwd != "/repo" {
		t.Fatalf("header: %q %q", info.ID, info.Cwd)
	}
	// cumulative totals of the whole session file (assistant messages + usage
	// entries), as get_session_stats reports them
	if info.Tokens.Input != 2031 || info.Tokens.Output != 303 || info.Tokens.CacheRead != 3840 || info.Tokens.Total != 6174 {
		t.Fatalf("tokens: %+v", info.Tokens)
	}
	if info.Requests != 4 {
		t.Fatalf("requests: %d (error/aborted assistant messages are not calls)", info.Requests)
	}
	// context fill: the last valid assistant usage's totalTokens (Pi's
	// calculateContextTokens), provider-reported
	if info.Context != 1544 {
		t.Fatalf("context: %d", info.Context)
	}
	// the active model is the one of the latest assistant message (the CLI
	// --model override), not the older model_change entry
	if info.Model != "openrouter/liquid/lfm-3-1.7b:free" || info.Provider != "openrouter" {
		t.Fatalf("model: %q / %q", info.Model, info.Provider)
	}
}

func TestContextTokens(t *testing.T) {
	t.Parallel()
	if got := contextTokens(usage{Input: 10, Output: 5, CacheRead: 100, Total: 115}); got != 115 {
		t.Fatalf("totalTokens preferred: %d", got)
	}
	if got := contextTokens(usage{Input: 10, Output: 5, CacheRead: 100, CacheWrite: 2}); got != 117 {
		t.Fatalf("fallback sum: %d", got)
	}
}
