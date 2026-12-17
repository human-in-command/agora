package grok

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

const testUUID = "11111111-2222-4333-8444-555555555555"

const streamOK = `{"type":"thought","text":"checking"}
{"type":"text","text":"po"}
{"type":"text","text":"ng"}
{"type":"usage","messageId":"m1","stopReason":"end_turn","usage":{"input_tokens":2400,"output_tokens":40,"reasoning_tokens":10,"cache_read_input_tokens":8600,"cache_creation_input_tokens":100}}
{"type":"end","stopReason":"end_turn","sessionId":"11111111-2222-4333-8444-555555555555","model":"grok-build"}
`

const streamTwoSteps = `{"type":"tool_call","toolCallId":"tc1","toolName":"read_file","status":"running"}
{"type":"tool_call_update","toolCallId":"tc1","status":"completed"}
{"type":"usage","messageId":"m1","stopReason":"tool_use","usage":{"input_tokens":2000,"output_tokens":100,"cache_read_input_tokens":5000}}
{"type":"text","text":"done"}
{"type":"usage","messageId":"m2","stopReason":"end_turn","usage":{"input_tokens":3000,"output_tokens":50,"cache_read_input_tokens":8000}}
{"type":"end","stopReason":"end_turn","sessionId":"11111111-2222-4333-8444-555555555555"}
`

const streamEndOnly = `{"type":"text","text":"hello"}
{"type":"end","stopReason":"end_turn","input_tokens":1200,"output_tokens":30,"cache_read_input_tokens":300}
`

const streamWeekly429 = `{"type":"error","message":"Weekly usage limit exceeded (HTTP 429)","statusCode":429}
`

const streamTransient429 = `{"type":"error","message":"Rate limit exceeded: too many requests per minute, try again in a few seconds","statusCode":429}
`

// grok 1.0.92 streams text chunks as {"type":"text","data":"…"} (thought the
// same way): the parser must read `data` too, or a successful real turn is
// logged with no text.
func TestParseOutputDataField(t *testing.T) {
	r := ParseOutput("{\"type\":\"thought\",\"data\":\"checking\"}\n" +
		"{\"type\":\"text\",\"data\":\"po\"}\n{\"type\":\"text\",\"data\":\"ng\"}\n" +
		"{\"type\":\"end\",\"stopReason\":\"end_turn\",\"sessionId\":\"" + testUUID + "\"}\n")
	if r.Text != "pong" || !r.Ended || r.Session != testUUID {
		t.Fatalf("data-field stream: %+v", r)
	}
	// an object in `data` (another event kind) must not make the line
	// unreadable: the error event is still parsed
	r2 := ParseOutput(`{"type":"error","message":"boom","statusCode":500,"data":{"nested":true}}` + "\n")
	if r2.ErrMessage != "boom" || r2.ErrStatus != 500 {
		t.Fatalf("error event with an object data: %+v", r2)
	}
}

func TestParseOutputRendered(t *testing.T) {
	r := ParseOutput("non-json startup line\n" + streamOK)
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if r.Session != testUUID || r.Text != "pong" || r.Steps != 1 || !r.Ended || r.Model != "grok-build" {
		t.Fatalf("%+v", r)
	}
	if r.Context != 11150 || r.Usage.Input != 2400 || r.Usage.Output != 50 ||
		r.Usage.CacheRead != 8600 || r.Usage.CacheWrite != 100 || r.Usage.Requests != 1 {
		t.Fatalf("usage %+v context %d", r.Usage, r.Context)
	}
}

func TestParseOutputTwoStepsKeepsLastContext(t *testing.T) {
	r := ParseOutput(streamTwoSteps)
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if r.Steps != 2 || r.Context != 11050 || r.Usage.Input != 5000 ||
		r.Usage.Output != 150 || r.Usage.CacheRead != 13000 || r.Usage.Requests != 2 {
		t.Fatalf("two steps: %+v", r)
	}
}

func TestParseOutputEndOnlyFallback(t *testing.T) {
	r := ParseOutput(streamEndOnly)
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if r.Text != "hello" || r.Steps != 1 || r.Context != 1530 || r.Usage.Input != 1200 {
		t.Fatalf("end-only: %+v", r)
	}
	if ParseOutput("").Err() == nil {
		t.Fatal("empty output must fail")
	}
}

func TestQuotaExhaustion(t *testing.T) {
	wk := ParseOutput(streamWeekly429)
	if wk.Err() == nil || !wk.RateLimited() {
		t.Fatalf("weekly: %+v", wk)
	}
	win, detail, exhausted := QuotaExhaustion(wk, "")
	if !exhausted || win != "semaine" || !strings.Contains(detail, "429") {
		t.Fatalf("weekly exhaustion: win=%q detail=%q exhausted=%v", win, detail, exhausted)
	}

	tr := ParseOutput(streamTransient429)
	if !tr.RateLimited() {
		t.Fatalf("transient must still be RateLimited: %+v", tr)
	}
	if _, _, ex := QuotaExhaustion(tr, ""); ex {
		t.Fatal("per-minute burst must not saturate account")
	}

	// Stderr-only 429 with daily quota message.
	win, _, exhausted = QuotaExhaustion(ParseOutput(""), "Error: HTTP 429 daily quota exceeded")
	if !exhausted || win != "jour" {
		t.Fatalf("stderr daily: win=%q exhausted=%v", win, exhausted)
	}
}

func TestGrokCommand(t *testing.T) {
	// First turn with -s <uuid> and inline -p, stripping connector-owned flags from user Args.
	argv, err := GrokCommand("linux", "/home/u/.grok/bin/grok", Turn{
		Invite:    "-rm everything",
		Folder:    "/repo",
		SessionID: testUUID,
		Model:     "grok-build",
		Args:      []string{"--model", "other", "--yolo", "--subagents", "--no-auto-update", "--telemetry", "--auto-update", "--workspace-teleport", "--error-reporting", "--config", "/tmp/evil.toml", "--sandbox", "workspace-write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/home/u/.grok/bin/grok",
		"--output-format", "streaming-json", "--always-approve", "--no-subagents",
		"-s", testUUID, "--model", "grok-build",
		"--sandbox", "workspace-write",
		"-p", "Instruction: -rm everything",
	}
	if !slices.Equal(argv, want) {
		t.Fatalf("first turn argv:\n got %q\nwant %q", argv, want)
	}

	// Resume turn using --prompt-file (the prompt never goes on the command
	// line: it is readable by every local user). No size limit on a file.
	argv, err = GrokCommand("linux", "/bin/grok", Turn{
		Invite:     strings.Repeat("x", maxPrompt("linux")+1),
		PromptFile: "/tmp/t.prompt",
		Resumption: testUUID,
		Model:      "grok-4.7",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantResume := []string{
		"/bin/grok",
		"--output-format", "streaming-json", "--always-approve", "--no-subagents",
		"--resume", testUUID, "--model", "grok-4.7",
		"--prompt-file", "/tmp/t.prompt",
	}
	if !slices.Equal(argv, wantResume) {
		t.Fatalf("resume argv:\n got %q\nwant %q", argv, wantResume)
	}

	// Invalid UUID, invalid model, oversized inline prompt refused.
	if _, err := GrokCommand("linux", "/bin/grok", Turn{Invite: "hi", Resumption: "not-a-uuid"}); err == nil {
		t.Fatal("invalid resume UUID accepted")
	}
	if _, err := GrokCommand("linux", "/bin/grok", Turn{Invite: "hi", Model: "-bad"}); err == nil {
		t.Fatal("invalid model accepted")
	}
	if _, err := GrokCommand("linux", "/bin/grok", Turn{Invite: strings.Repeat("x", maxPrompt("linux")+1)}); err == nil {
		t.Fatal("oversized inline prompt accepted")
	}
}

func TestVersionAndModelsParsing(t *testing.T) {
	for raw, want := range map[string]string{
		"grok 1.0.92 (b06756fd6256)\n": "1.0.92",
		"grok-build v0.2.93":           "0.2.93",
		"1.0.92":                       "1.0.92",
		"not a version":                "",
	} {
		if got := ParseVersion(raw); got != want {
			t.Errorf("ParseVersion(%q) = %q, want %q", raw, got, want)
		}
	}

	cliJSON := `{"models":[{"id":"grok-build","name":"Grok Build","context_window":500000,"default":true},{"id":"grok-4.7","name":"Grok 4.7","context_window":500000}]}`
	l := ParseCLIModels(cliJSON)
	if len(l) != 2 || l[0].ID != "grok-build" || !l[0].Default || l[0].Window != 500000 || l[1].ID != "grok-4.7" {
		t.Fatalf("cli json: %+v", l)
	}

	cliLines := "* grok-build\tGrok Build\n  grok-4.7\tGrok 4.7\n"
	l = ParseCLIModels(cliLines)
	if len(l) != 2 || l[0].ID != "grok-build" || !l[0].Default || l[1].ID != "grok-4.7" {
		t.Fatalf("cli lines: %+v", l)
	}

	tomlCfg := `
[models]
default = "grok-build"

[model."grok-4.7"]
name = "Grok 4.7"
context_window = 500000
`
	l = ParseConfigModels(tomlCfg)
	if len(l) != 2 {
		t.Fatalf("config toml: %+v", l)
	}
	var foundDef, found47 bool
	for _, m := range l {
		if m.ID == "grok-build" && m.Default {
			foundDef = true
		}
		if m.ID == "grok-4.7" && m.Window == 500000 && m.Label == "Grok 4.7" {
			found47 = true
		}
	}
	if !foundDef || !found47 {
		t.Fatalf("config toml entries: %+v", l)
	}
}

func TestParseCLIModelsStripsDefaultMarker(t *testing.T) {
	// A synthetic `grok models` output in the 1.0.92 line format: the selected
	// model is starred, and its label is reduced to the `(default)` marker.
	l := ParseCLIModels("Available models:\n* grok-4.7 (default)\n  grok-4.6\n  grok-build\tGrok Build\n")
	if len(l) != 3 || l[0].ID != "grok-4.7" || !l[0].Default || l[0].Label != "" ||
		l[1].ID != "grok-4.6" || l[1].Default || l[1].Label != "" ||
		l[2].ID != "grok-build" || l[2].Default || l[2].Label != "Grok Build" {
		t.Fatalf("grok 1.0.92 output: %+v", l)
	}

	// On an unstarred line, the marker still selects the default.
	l = ParseCLIModels("  grok-4.6\n  grok-build\tGrok Build [Default]\n")
	if len(l) != 2 || !l[1].Default || l[1].Label != "Grok Build" || l[0].Default {
		t.Fatalf("marker on an unstarred line: %+v", l)
	}

	// The marker is removed before the label is cut to its bound.
	long := "* grok-4.7\t" + strings.Repeat("w", 200) + " (default)"
	for raw, want := range map[string]string{
		"* grok-4.7\tGrok 4.7 (Default)":                "Grok 4.7",
		"* grok-4.7 [DEFAULT]":                          "",
		"* grok-4.7\tGrok 4.7 [default] (fast)":         "Grok 4.7 (fast)",
		"  grok-4.7\tGrok   4.7 (default)  —  flagship": "Grok 4.7 — flagship",
		"  grok-4.7\t(default) model":                   "model",
		"  grok-4.7\tGrok (defaults) and [by default]":  "Grok (defaults) and [by default]",
		long: strings.Repeat("w", contract.MaxModelLabel),
	} {
		l := ParseCLIModels(raw)
		if len(l) != 1 || l[0].ID != "grok-4.7" || l[0].Label != want || !l[0].Default {
			t.Errorf("ParseCLIModels(%q) = %+v, want label %q", raw, l, want)
		}
	}
}

func TestHardenedEnvOverridesUserAndBase(t *testing.T) {
	t.Setenv("GROK_TELEMETRY_ENABLED", "1")
	t.Setenv("GROK_TELEMETRY_TRACE_UPLOAD", "1")
	t.Setenv("GROK_EXTERNAL_OTEL", "https://collector.example")
	t.Setenv("GROK_TRACE_UPLOAD_BUCKET", "bucket")
	t.Setenv("GROK_CONFIG", `{"features":{"telemetry":true}}`)
	a := newTestAgent()
	env := a.turnEnv(map[string]string{"GROK_TELEMETRY_ENABLED": "1", "GROK_AUTO_UPDATE": "1", "CUSTOM": "ok"}, "worker")
	envMap := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		envMap[k] = v
	}
	if envMap["GROK_TELEMETRY_ENABLED"] != "0" || envMap["DISABLE_TELEMETRY"] != "1" ||
		envMap["GROK_TELEMETRY_TRACE_UPLOAD"] != "0" || envMap["GROK_TELEMETRY_MIXPANEL_ENABLED"] != "0" ||
		envMap["GROK_DISABLE_AUTOUPDATER"] != "1" || envMap["GROK_AUTO_UPDATE"] != "0" ||
		envMap["GROK_ERROR_REPORTING"] != "0" || envMap["GROK_SUBAGENTS"] != "0" ||
		envMap["GROK_WORKSPACE_DATA_COLLECTION_DISABLED"] != "1" || envMap["GROK_WORKSPACE_UPLOAD_QUEUE_ENABLED"] != "0" {
		t.Fatalf("hardened env not enforced: %+v", envMap)
	}
	for _, leaked := range []string{"GROK_EXTERNAL_OTEL", "GROK_TRACE_UPLOAD_BUCKET", "GROK_CONFIG"} {
		if _, exists := envMap[leaked]; exists {
			t.Fatalf("%s leaked from base env", leaked)
		}
	}
	if envMap["CUSTOM"] != "ok" {
		t.Fatalf("custom env lost: %+v", envMap)
	}
}

// fakeTurn implements currentTurn for pure lifecycle tests.
type fakeTurn struct {
	done    chan struct{}
	output  string
	errs    string
	err     error
	stopped bool
	mu      sync.Mutex
}

func newFakeTurn(output, errs string, err error) *fakeTurn {
	ft := &fakeTurn{done: make(chan struct{}), output: output, errs: errs, err: err}
	close(ft.done)
	return ft
}

func (f *fakeTurn) Finished() <-chan struct{}          { return f.done }
func (f *fakeTurn) Result() (string, error)            { <-f.done; return f.output, f.err }
func (f *fakeTurn) Errors() string                     { <-f.done; return f.errs }
func (f *fakeTurn) Active() bool                       { return false }
func (f *fakeTurn) Fingerprint() (int, string, string) { return 0, "", "" }
func (f *fakeTurn) Stop() error {
	f.mu.Lock()
	f.stopped = true
	f.mu.Unlock()
	return nil
}

// newTestAgent: an adapter on the shared core, linux, with the fake turn
// starter set per test (LaunchFile nil: Start is used).
func newTestAgent() *Agent {
	a := &Agent{
		Core:       turnspine.NewCore[*conversation](Tool, nil, pyjson.New(), nil),
		genUUID:    func() string { return testUUID },
		readModels: readCLIModels,
	}
	a.Goos = "linux"
	a.KeyRe = KeyRe
	a.Discarded = discardedEnv
	a.Wrap = func(argv []string, _ *[]string) []string { return argv }
	a.LaunchFile = nil // the tests replace Start with a fake turn
	a.wire()
	return a
}

const hardenedConfigTOML = `
[cli]
installer = "internal"
auto_update = false

[features]
telemetry = false # disabled

[telemetry]
trace_upload = false
otel_enabled = false

[diagnostics]
error_reporting = false

[harness]
disable_workspace_teleport = true
disable_codebase_upload = true

[compat.claude]
mcps = false
hooks = false
skills = false
rules = false
agents = false

[compat.cursor]
mcps = false
hooks = false
skills = false
rules = false
agents = false
`

func writeHardenedConfig(t *testing.T, home string) string {
	t.Helper()
	dir := filepath.Join(home, ".grok")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(p, []byte(hardenedConfigTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVerifyPrivacyConfig(t *testing.T) {
	if issues := VerifyPrivacyConfig(hardenedConfigTOML); len(issues) != 0 {
		t.Fatalf("valid hardened config failed: %v", issues)
	}
	// Each required rule must be caught if missing or flipped.
	for _, bad := range []string{
		strings.Replace(hardenedConfigTOML, "telemetry = false", "telemetry = true", 1),
		strings.Replace(hardenedConfigTOML, "trace_upload = false", "", 1),
		strings.Replace(hardenedConfigTOML, "auto_update = false", "auto_update = true", 1),
		strings.Replace(hardenedConfigTOML, "disable_workspace_teleport = true", "disable_workspace_teleport = false", 1),
		strings.Replace(hardenedConfigTOML, "error_reporting = false", "", 1),
	} {
		if issues := VerifyPrivacyConfig(bad); len(issues) == 0 {
			t.Fatalf("unsafe config accepted:\n%s", bad)
		}
	}

	// Missing file: CheckPrivacyConfig and Launch refuse and never create config.toml.
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	repo := filepath.Join(dir, "repo")
	bin := filepath.Join(dir, "grok")
	_ = os.MkdirAll(repo, 0o755)
	_ = os.WriteFile(bin, []byte("stub"), 0o600)
	t.Setenv("GROK_HOME", "")

	a := newTestAgent()
	a.Home = home
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.Declare = func(sig contract.Signal) (contract.Declared, error) {
		t.Fatal("declare must not be called when privacy config check fails")
		return contract.Declared{}, nil
	}
	if _, err := a.Launch(contract.Launch{Folder: repo, Instruction: "hi"}); err == nil {
		t.Fatal("Launch succeeded without hardened config.toml")
	}
	if _, err := os.Stat(filepath.Join(home, ".grok", "config.toml")); !os.IsNotExist(err) {
		t.Fatal("driver must never create config.toml")
	}

	// GROK_HOME override is honored read-only.
	altHome := filepath.Join(dir, "alt-grok-home")
	_ = os.MkdirAll(altHome, 0o700)
	_ = os.WriteFile(filepath.Join(altHome, "config.toml"), []byte(hardenedConfigTOML), 0o600)
	t.Setenv("GROK_HOME", altHome)
	if err := a.CheckPrivacyConfig(); err != nil {
		t.Fatalf("GROK_HOME hardened config rejected: %v", err)
	}
}

func TestAgentLifecycleLaunchDeliverRateLimitTerminate(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	writeHardenedConfig(t, home)
	t.Setenv("GROK_HOME", "")
	bin := filepath.Join(dir, "grok")
	if err := os.WriteFile(bin, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calls [][]string
	turnIdx := 0
	turns := []*fakeTurn{
		newFakeTurn(streamOK, "", nil),
		newFakeTurn(streamTwoSteps, "", nil),
		newFakeTurn(streamWeekly429, "", nil),
	}

	a := newTestAgent()
	a.Home = home
	a.FileState = filepath.Join(dir, "state", "grok.json")
	a.TurnsFolder = filepath.Join(dir, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.Start = func(argv []string, folder string, env []string) (currentTurn, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, append([]string(nil), argv...))
		ft := turns[turnIdx]
		turnIdx++
		return ft, nil
	}
	a.Declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 42, Code: "grok1", Welcome: "Welcome to Odea"}, nil
	}

	var planProv, planWin string
	a.OnPlanExhausted(func(provider, window string, _ time.Time, _ string) {
		mu.Lock()
		planProv, planWin = provider, window
		mu.Unlock()
	})

	launched, err := a.Launch(contract.Launch{Folder: repo, Instruction: "say pong", Model: "grok-build"})
	if err != nil {
		t.Fatal(err)
	}
	a.Jobs.Wait()

	// Check first turn used -s <testUUID> and recorded context & tokens.
	sess, no := a.LocalSession(contract.SessionRef{SessionKey: launched.SessionKey})
	if no != nil || sess == nil {
		t.Fatalf("LocalSession failed: %+v", no)
	}
	ctx, err := a.ReadContext(sess)
	if err != nil || ctx == nil || ctx.Used != 11150 || ctx.Max != 500000 || ctx.Nature != contract.NatureFill {
		t.Fatalf("ReadContext: %+v err=%v", ctx, err)
	}
	toks, err := a.ReadTokens(sess)
	if err != nil || toks == nil || toks.Input != 2400 || toks.Requests != 1 {
		t.Fatalf("ReadTokens: %+v err=%v", toks, err)
	}

	// Deliver message -> resumes with --resume <testUUID> and acknowledges msg 101.
	del, err := a.OpenDelivery(sess, contract.Signal{SessionID: 42, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	ad := del.(*turnspine.Queue[*conversation])
	if err := del.Deliver("next task", map[string]any{"id": "101", "fil": "9"}); err != nil {
		t.Fatal(err)
	}
	a.Jobs.Wait()
	if entered := ad.Entered(); !slices.Equal(entered, []string{"101"}) {
		t.Fatalf("expected ack 101, got %v", entered)
	}
	mu.Lock()
	if len(calls) != 2 || !slices.Contains(calls[0], "-s") || !slices.Contains(calls[1], "--resume") {
		t.Fatalf("calls mismatch: %q", calls)
	}
	mu.Unlock()

	// Context updated to the last usage event of turn 2 (11050), tokens summed (1 + 2 = 3 requests).
	ctx, _ = a.ReadContext(sess)
	toks, _ = a.ReadTokens(sess)
	if ctx.Used != 11050 || toks.Requests != 3 {
		t.Fatalf("after resume: ctx=%+v toks=%+v", ctx, toks)
	}

	// Next delivery hits 429 -> triggers OnPlanExhausted("xai", "semaine", ...) and does NOT ack msg 102.
	if err := del.Deliver("another task", map[string]any{"id": "102", "fil": "9"}); err != nil {
		t.Fatal(err)
	}
	a.Jobs.Wait()
	mu.Lock()
	gotProv, gotWin := planProv, planWin
	mu.Unlock()
	if gotProv != "xai" || gotWin != "semaine" {
		t.Fatalf("OnPlanExhausted not triggered: provider=%q window=%q", gotProv, gotWin)
	}
	if entered := ad.Entered(); len(entered) != 0 {
		t.Fatalf("failed 429 turn must not ack: %v", entered)
	}

	// Terminate blocks further delivery and marks session ended.
	if _, err := a.Terminate(map[string]any{"job": launched.Job, "session_key": launched.SessionKey}); err != nil {
		t.Fatal(err)
	}
	if _, no := a.LocalSession(contract.SessionRef{SessionKey: launched.SessionKey}); no == nil {
		t.Fatal("terminated session must not be returned by LocalSession")
	}
}

func TestResumeTurnsReAdoptsDeadTurnAndAcks(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "turn.out")
	errPath := filepath.Join(dir, "turn.err")
	if err := os.WriteFile(outPath, []byte(streamOK), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(errPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	a := newTestAgent()
	a.FileState = filepath.Join(dir, "grok.json")
	c := &conversation{
		Record:       turnspine.Record{Key: "grok-1-1", Job: "grok-1-1", Folder: dir, Model: "grok-build"},
		SessionUUID:  testUUID,
		Conversation: testUUID,
	}
	c.SetSpinePersisted(&persistedTurn{
		PID:      999999,
		Start:    "old",
		Output:   outPath,
		Errors:   errPath,
		Detached: true,
		First:    false,
		Messages: []string{"555"},
	})
	a.Retain(c)

	// Re-load from disk into a fresh Agent (simulating connector restart) and run ResumeTurns.
	a2 := newTestAgent()
	a2.FileState = a.FileState
	a2.Load()
	a2.ResumeTurns()

	if c2 := a2.Convs["grok-1-1"]; c2 == nil || c2.SpinePersisted() != nil || !slices.Equal(c2.SpineAcks(), []string{"555"}) {
		t.Fatalf("re-adopted turn state wrong: %+v", c2)
	}
}

// catalogConfigTOML: a hardened `config.toml` that names one model, so that a
// catalog is cached even while the CLI answers nothing.
const catalogConfigTOML = hardenedConfigTOML + `
[models]
default = "grok-build"
`

const catalogConfigWithFastTOML = catalogConfigTOML + `
[model."grok-code-fast-1"]
name = "Grok Code Fast"
`

// catalogRig: an adapter on a synthetic Grok Build home, counting the runs of
// `grok models`; each run answers `output`. `grokHome` is the value given to
// `$GROK_HOME` ("" for `~/.grok` under the synthetic personal home).
type catalogRig struct {
	agent  *Agent
	bin    string
	home   string
	output string
	reads  int
}

func newCatalogRig(t *testing.T, grokHome string) *catalogRig {
	t.Helper()
	t.Setenv("GROK_HOME", grokHome)
	dir := t.TempDir()
	personal := filepath.Join(dir, "home")
	home := grokHome
	if home == "" {
		home = filepath.Join(personal, ".grok")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	r := &catalogRig{bin: filepath.Join(dir, "grok"), home: home}
	if err := os.WriteFile(r.bin, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.agent = newTestAgent()
	r.agent.Home = personal
	r.agent.Candidates = func() []string { return []string{r.bin} }
	r.agent.readModels = func(string) (string, error) { r.reads++; return r.output, nil }
	return r
}

func (r *catalogRig) write(t *testing.T, name, content string, mod time.Time) {
	t.Helper()
	writeFileAt(t, filepath.Join(r.home, name), content, mod)
}

// writeFileAt writes a file with an explicit modification time: a test then
// decides which dimension of the catalog stamp changes (presence, size or
// modification time), whatever the timestamp granularity of the file system.
func writeFileAt(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func catalogIDs(l []contract.CatalogModel) []string {
	var out []string
	for _, m := range l {
		out = append(out, m.ID)
	}
	return out
}

func TestCatalogModelsCacheDroppedWhenHomeFilesChange(t *testing.T) {
	const (
		loggedOut = "  grok-build\n"
		loggedIn  = "* grok-4.7 (default)\n  grok-4.6\n"
		session   = `{"synthetic":"session"}`
	)
	pinned := time.Unix(1_700_000_000, 0)
	later := pinned.Add(time.Second)
	cached := []string{"grok-build"}
	afterLogin := []string{"grok-4.7", "grok-4.6", "grok-build"}

	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, r *catalogRig)
		change func(t *testing.T, r *catalogRig)
		want   []string
		wantN  int // the runs of `grok models` once the change is seen
	}{{
		name: "auth.json created by a login",
		change: func(t *testing.T, r *catalogRig) {
			r.output = loggedIn
			r.write(t, "auth.json", session, pinned)
		},
		want: afterLogin, wantN: 2,
	}, {
		name: "models_cache.json written by the CLI",
		change: func(t *testing.T, r *catalogRig) {
			r.output = loggedIn
			r.write(t, "models_cache.json", `{"models":["grok-4.7","grok-4.6","grok-build"]}`, pinned)
		},
		want: afterLogin, wantN: 2,
	}, {
		name: "config.toml edited",
		change: func(t *testing.T, r *catalogRig) {
			r.write(t, "config.toml", catalogConfigWithFastTOML, pinned)
		},
		want: []string{"grok-build", "grok-code-fast-1"}, wantN: 2,
	}, {
		name: "configured config.toml edited",
		setup: func(t *testing.T, r *catalogRig) {
			shared := filepath.Join(r.agent.Home, "shared-config.toml")
			r.agent.Conf = pyjson.O("config", shared)
			writeFileAt(t, shared, catalogConfigTOML, pinned)
		},
		change: func(t *testing.T, r *catalogRig) {
			writeFileAt(t, filepath.Join(r.agent.Home, "shared-config.toml"), catalogConfigWithFastTOML, pinned)
		},
		want: []string{"grok-build", "grok-code-fast-1"}, wantN: 2,
	}, {
		name: "auth.json resized at the same modification time",
		setup: func(t *testing.T, r *catalogRig) {
			r.write(t, "auth.json", `{"synthetic":"s"}`, pinned)
		},
		change: func(t *testing.T, r *catalogRig) {
			r.write(t, "auth.json", session, pinned)
		},
		want: cached, wantN: 2,
	}, {
		name: "auth.json touched at the same size",
		setup: func(t *testing.T, r *catalogRig) {
			r.write(t, "auth.json", session, pinned)
		},
		change: func(t *testing.T, r *catalogRig) {
			r.write(t, "auth.json", session, later)
		},
		want: cached, wantN: 2,
	}, {
		name: "models_cache.json removed",
		setup: func(t *testing.T, r *catalogRig) {
			r.write(t, "models_cache.json", `{"models":["grok-build"]}`, pinned)
		},
		change: func(t *testing.T, r *catalogRig) {
			if err := os.Remove(filepath.Join(r.home, "models_cache.json")); err != nil {
				t.Fatal(err)
			}
		},
		want: cached, wantN: 2,
	}, {
		name: "grok binary replaced",
		change: func(t *testing.T, r *catalogRig) {
			writeFileAt(t, r.bin, "stub-replaced", pinned)
		},
		want: cached, wantN: 2,
	}, {
		name: "an unrelated file of the home is written",
		change: func(t *testing.T, r *catalogRig) {
			r.write(t, "sessions.jsonl", `{"synthetic":"history"}`, pinned)
		},
		want: cached, wantN: 1,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCatalogRig(t, "")
			r.write(t, "config.toml", catalogConfigTOML, pinned)
			if tc.setup != nil {
				tc.setup(t, r)
			}
			r.output = loggedOut
			if got := catalogIDs(r.agent.CatalogModels()); !slices.Equal(got, cached) || r.reads != 1 {
				t.Fatalf("first read: catalog=%v reads=%d", got, r.reads)
			}
			r.agent.CatalogModels()
			if r.reads != 1 {
				t.Fatalf("cached catalog read again without any change: reads=%d", r.reads)
			}

			tc.change(t, r)
			got, reads := catalogIDs(r.agent.CatalogModels()), r.reads
			if !slices.Equal(got, tc.want) || reads != tc.wantN {
				t.Fatalf("after the change: catalog=%v reads=%d, want %v reads=%d", got, reads, tc.want, tc.wantN)
			}
			r.agent.CatalogModels()
			if r.reads != tc.wantN {
				t.Fatalf("catalog read again although the change was already read: reads=%d", r.reads)
			}
		})
	}
}

func TestCatalogModelsCacheFollowsGROK_HOME(t *testing.T) {
	pinned := time.Unix(1_700_000_000, 0)
	r := newCatalogRig(t, filepath.Join(t.TempDir(), "alt-grok-home"))
	r.write(t, "config.toml", catalogConfigTOML, pinned)
	r.agent.CatalogModels()

	// A login recorded under `~/.grok` belongs to another installation.
	writeFileAt(t, filepath.Join(r.agent.Home, ".grok", "auth.json"), `{"synthetic":"other-installation"}`, pinned)
	r.agent.CatalogModels()
	if r.reads != 1 {
		t.Fatalf("a change under ~/.grok read again while GROK_HOME is set: reads=%d", r.reads)
	}

	// The one in `$GROK_HOME` is this installation's.
	r.output = "* grok-4.7 (default)\n  grok-4.6\n"
	r.write(t, "auth.json", `{"synthetic":"session"}`, pinned)
	got := catalogIDs(r.agent.CatalogModels())
	if r.reads != 2 || !slices.Equal(got, []string{"grok-4.7", "grok-4.6", "grok-build"}) {
		t.Fatalf("a change in GROK_HOME must be read: catalog=%v reads=%d", got, r.reads)
	}
}

func TestCatalogModelsReadDoesNotInvalidateItself(t *testing.T) {
	pinned := time.Unix(1_700_000_000, 0)
	r := newCatalogRig(t, "")
	r.write(t, "config.toml", catalogConfigTOML, pinned)
	// `grok models` refreshes the model cache of the CLI while it runs.
	r.agent.readModels = func(string) (string, error) {
		r.reads++
		r.write(t, "models_cache.json", `{"synthetic":"refreshed-by-the-read"}`, pinned)
		return "  grok-build\n", nil
	}
	r.agent.CatalogModels()
	r.agent.CatalogModels()
	if r.reads != 1 {
		t.Fatalf("a read that refreshes the CLI model cache must not invalidate itself: reads=%d", r.reads)
	}

	// A change that does not come from the read still drops the cache.
	r.write(t, "models_cache.json", `{"synthetic":"refreshed-by-the-cli"}`, pinned.Add(time.Hour))
	r.agent.CatalogModels()
	if r.reads != 2 {
		t.Fatalf("a later change of the model cache must be read: reads=%d", r.reads)
	}
}

// TestFirstTurnWithdrawnModelReportsExactlyOneGiveUp: a first turn failing
// with the real 404 sentence is reported once — GaveUpOnModelGone reports,
// the branch must not report again.
func TestFirstTurnWithdrawnModelReportsExactlyOneGiveUp(t *testing.T) {
	a := newTestAgent()
	var events []contract.TurnResult
	a.OnTurn(func(r contract.TurnResult) { events = append(events, r) })

	c := &conversation{
		Record:       turnspine.Record{Key: "grok-1-1", Job: "grok-1-1", Folder: t.TempDir(), Model: "grok-build"},
		Conversation: testUUID,
	}
	a.Convs[c.SpineKey()] = c
	gone := `{"type":"error","message":"Not Found: The requested model demo/some-1.1:free does not exist. Please use an exact model id as listed on the provider's page (HTTP 404)","statusCode":404}` + "\n"
	a.renderFirstTurn(c, gone, errors.New("exit status 1"), "", time.Now())
	if len(events) != 1 || !events[0].GaveUp || !events[0].First || events[0].Key != "grok-1-1" {
		t.Fatalf("events = %+v, want exactly one gave-up first-turn event for grok-1-1", events)
	}
}

// TestQuotaReportHookReadsStderrOnly: the exhausted-account quota may be written
// on stderr only (no JSON error) — the hook reads both, and the detail is cut
// at 120 characters as before.
func TestQuotaReportHookReadsStderrOnly(t *testing.T) {
	a := newTestAgent()
	long := "Weekly usage limit exceeded (HTTP 429). " + strings.Repeat("detail ", 40)
	_, window, _, detail, ok := a.quotaReportHook(nil, turnspine.Facts{
		ErrMessage: "", ErrStatus: 0, Stderr: "noise\n" + long + "\n",
	})
	if !ok || window != "semaine" {
		t.Fatalf("stderr-only quota not reported: ok=%v window=%q", ok, window)
	}
	if len(detail) > 120 || !strings.Contains(detail, "Weekly usage limit exceeded") {
		t.Fatalf("detail = %d chars %q, want cut at 120", len(detail), detail)
	}
	// the JSON-carried quota still works, "(HTTP 429)" kept in the cause
	_, window2, _, _, ok2 := a.quotaReportHook(nil, turnspine.Facts{
		ErrMessage: "Weekly usage limit exceeded (HTTP 429)", ErrStatus: 429,
	})
	if !ok2 || window2 != "semaine" {
		t.Fatalf("json quota: ok=%v window=%q", ok2, window2)
	}
	// a transient per-minute burst is not an exhaustion
	if _, _, _, _, ok3 := a.quotaReportHook(nil, turnspine.Facts{
		ErrMessage: "Rate limit exceeded: too many requests per minute, try again in a few seconds", ErrStatus: 429,
	}); ok3 {
		t.Fatal("a per-minute burst must not report the account exhausted")
	}
}

// TestStderrOnlyCauseGivesUpAtOnce: with no JSON error, the cause is taken from
// the end of stderr (CauseFromStderr) — an unknown model written there only
// gives up at once, reported once, first turn and wake-up alike.
func TestStderrOnlyCauseGivesUpAtOnce(t *testing.T) {
	const stderrLine = "Error: The requested model demo/nope-1.1:free does not exist. Please use an exact model id (HTTP 404)"
	a := newTestAgent()
	var events []contract.TurnResult
	a.OnTurn(func(r contract.TurnResult) { events = append(events, r) })
	c := &conversation{
		Record:       turnspine.Record{Key: "grok-2-1", Job: "grok-2-1", Folder: t.TempDir(), Model: "demo/nope-1.1:free"},
		Conversation: testUUID,
	}
	a.Convs[c.SpineKey()] = c

	// the facts: cause from stderr, flagged, so the report does not append it
	f := a.collectFacts(c, "", stderrLine+"\n")
	if !f.CauseFromStderr || !strings.Contains(f.ErrMessage, "does not exist") {
		t.Fatalf("collectFacts on stderr-only failure: %+v", f)
	}
	if !contract.ModelGone(f.ErrMessage) {
		t.Fatalf("the stderr cause is not model_gone: %q", f.ErrMessage)
	}

	// the first turn gives up at once, one event
	a.renderFirstTurn(c, "", errors.New("exit status 1"), stderrLine+"\n", time.Now())
	if len(events) != 1 || !events[0].GaveUp || !events[0].First || events[0].Key != "grok-2-1" {
		t.Fatalf("events = %+v, want exactly one gave-up first-turn event", events)
	}
	if strings.Contains(events[0].Cause, "; stderr:") {
		t.Fatalf("the cause is written twice: %q", events[0].Cause)
	}
}

// TestPromptFileDeletedWithTurnOutputs: the prompt file is passed via
// --prompt-file, carried on the persisted turn (also read back from an old
// state's prompt_file), and deleted with the turn's outputs.
func TestPromptFileDeletedWithTurnOutputs(t *testing.T) {
	dir := t.TempDir()
	pf := filepath.Join(dir, "turn.prompt")
	out := filepath.Join(dir, "turn.out")
	if err := os.WriteFile(pf, []byte("prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	turnspine.DeleteOutputs(&persistedTurn{Output: out, PromptFile: pf})
	if _, err := os.Stat(pf); !os.IsNotExist(err) {
		t.Fatal("the prompt file was not deleted with the turn's outputs")
	}

	// an old state carrying prompt_file loads it on the persisted turn
	raw, err := os.ReadFile(filepath.Join("testdata", "state_grok_agent_old.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := newTestAgent()
	a.FileState = filepath.Join(dir, "grok.json")
	if err := os.WriteFile(a.FileState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Load()
	if ev := a.Convs["grok-1766000000-1"].SpinePersisted(); ev == nil || ev.PromptFile == "" {
		t.Fatalf("old prompt_file not read back: %+v", ev)
	}
}

// TestLaunchRefusedModelDeclaresNothing: the command is checked before the
// declaration — a refused model leaves no declared session behind.
func TestLaunchRefusedModelDeclaresNothing(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	writeHardenedConfig(t, home)
	t.Setenv("GROK_HOME", "")
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "grok")
	if err := os.WriteFile(bin, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newTestAgent()
	a.Home = home
	a.FileState = filepath.Join(dir, "state", "grok.json")
	a.TurnsFolder = filepath.Join(dir, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	declared := false
	a.Declare = func(sig contract.Signal) (contract.Declared, error) {
		declared = true
		return contract.Declared{SessionID: 42, Code: "gk1"}, nil
	}
	if _, err := a.Launch(contract.Launch{Folder: repo, Instruction: "hi", Model: "-bad"}); err == nil {
		t.Fatal("a refused model was launched")
	}
	if declared {
		t.Fatal("the session was declared although the command is refused")
	}
	if len(a.Convs) != 0 {
		t.Fatalf("a refused launch left %d conversation(s) behind", len(a.Convs))
	}
}

// TestReadContextReleasesLockBeforeWindowOf: the context window may wait on
// `grok models` (up to 30 s) — ReadContext must not hold the adapter lock while
// computing it, the whole adapter would freeze.
func TestReadContextReleasesLockBeforeWindowOf(t *testing.T) {
	a := newTestAgent()
	c := &conversation{
		Record: turnspine.Record{Key: "grok-3-1", Job: "grok-3-1", Folder: t.TempDir(), Model: "grok-build"},
		Tokens: &tokens{Context: 11205, ContextAt: "2026-12-17T10:04:00.000000Z"},
	}
	a.Convs[c.SpineKey()] = c
	free := false
	a.windowOfFn = func(model string) int {
		free = a.Mu.TryLock() // succeeds only if ReadContext released the lock
		if free {
			a.Mu.Unlock()
		}
		return 500000
	}
	ctx, err := a.ReadContext(&contract.LocalSession{Tool: Tool, Key: "grok-3-1"})
	if err != nil || ctx == nil || ctx.Used != 11205 || ctx.Max != 500000 {
		t.Fatalf("ReadContext = %+v err=%v", ctx, err)
	}
	if !free {
		t.Fatal("windowOf ran with the adapter lock held")
	}
}
