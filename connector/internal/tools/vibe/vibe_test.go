package vibe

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
)

const streamOK = `{"role":"system","content":"You are Vibe","message_id":"msg-sys-1"}
{"role":"user","content":"ping","message_id":"msg-usr-1"}
{"role":"assistant","content":"pong","message_id":"msg-asst-1"}
`

const exportOK31 = `{
  "schema_version": 1,
  "vibe_version": "3.1.5",
  "outcome": "finished",
  "exit_code": 0,
  "stop_reason": "end_turn",
  "session_id": "621d925a-aec2-4cfe-89d7-0eb286c7fa16",
  "usage": {
    "input_tokens": 2483,
    "output_tokens": 54,
    "cached_input_tokens": 1200,
    "total_tokens": 2537
  },
  "cost_usd": 0.0021,
  "steps": 2,
  "config": {
    "active_model": "mistral-large-4-0"
  },
  "journal_dir": "session"
}`

const metaOK = `{
  "session_id": "621d925a-aec2-4cfe-89d7-0eb286c7fa16",
  "environment": {"working_directory": "/work/repo"},
  "config": {"active_model": "mistral-large-4-0"},
  "stats": {
    "steps": 2,
    "session_prompt_tokens": 4100,
    "session_completion_tokens": 90,
    "context_tokens": 11205,
    "last_turn_prompt_tokens": 11151,
    "last_turn_completion_tokens": 54,
    "session_cost": 0.0021
  }
}`

const export429 = `{
  "schema_version": 1,
  "vibe_version": "3.1.5",
  "outcome": "infrastructure_failure",
  "exit_code": 2,
  "session_id": "621d925a-aec2-4cfe-89d7-0eb286c7fa16",
  "error": {
    "message": "Rate limit exceeded. Please wait a moment before trying again.",
    "code": "429"
  }
}`

const exportBudget = `{
  "schema_version": 1,
  "vibe_version": "3.1.5",
  "outcome": "infrastructure_failure",
  "exit_code": 2,
  "error": {
    "message": "Monthly budget credit balance exhausted (HTTP 429)",
    "code": "quota_exceeded"
  }
}`

const exportPriceLimit = `{
  "schema_version": 1,
  "vibe_version": "3.1.5",
  "outcome": "price_limit",
  "exit_code": 3,
  "session_id": "621d925a-aec2-4cfe-89d7-0eb286c7fa16",
  "error": {
    "message": "Max price limit reached"
  }
}`

func TestParseVersionAndHelpCaps(t *testing.T) {
	if got := parseVersion("vibe 3.1.5\n"); got != "3.1.5" {
		t.Fatalf("got %q", got)
	}
	if got := parseVersion("vibe 2.22.0\n"); got != "2.22.0" {
		t.Fatalf("got %q", got)
	}
	if got := parseVersion("3.1.5"); got != "3.1.5" {
		t.Fatalf("got %q", got)
	}
	caps31 := parseHelpCaps("Options:\n  --output-dir <DIR>\n  --model <ALIAS>\n  --thinking <LEVEL>\n")
	if !caps31.OutputDir || !caps31.ModelFlag || !caps31.ThinkingFlag {
		t.Fatalf("expected 3.1 caps, got %+v", caps31)
	}
	caps22 := parseHelpCaps("usage: vibe [-p [TEXT]] [--output {text,json,streaming}] [--resume [SESSION_ID]]")
	if caps22.OutputDir || caps22.ModelFlag || caps22.ThinkingFlag {
		t.Fatalf("expected 2.22 caps false, got %+v", caps22)
	}
}

func TestParseOutputStreamingAndJSONArray(t *testing.T) {
	r := ParseOutput("warning line\n" + streamOK)
	if r.Text != "pong" || r.Steps != 1 || !slices.Contains(r.MessageIDs, "msg-asst-1") {
		t.Fatalf("stream: %+v", r)
	}
	arr := `[{"role":"user","content":"hi","message_id":"m1"},{"role":"assistant","content":"hello","message_id":"m2"}]`
	ra := ParseOutput(arr)
	if ra.Text != "hello" || ra.Steps != 1 || !slices.Contains(ra.MessageIDs, "m2") {
		t.Fatalf("array: %+v", ra)
	}
}

func TestMergeResults31AndMeta(t *testing.T) {
	s := ParseOutput(streamOK)
	e := ParseExportJSON([]byte(exportOK31))
	m := ParseSessionMeta([]byte(metaOK))
	r := MergeResults(s, e, m, "", nil)
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if r.Session != "621d925a-aec2-4cfe-89d7-0eb286c7fa16" || r.Model != "mistral-large-4-0" {
		t.Fatalf("id/model: %+v", r)
	}
	if r.Text != "pong" || r.Steps != 2 {
		t.Fatalf("text/steps: %+v", r)
	}
	if r.Usage.Input != 2483-1200 || r.Usage.Output != 54 || r.Usage.CacheRead != 1200 || r.Usage.Requests != 2 {
		t.Fatalf("usage: %+v", r.Usage)
	}
	if r.Context != 11205 {
		t.Fatalf("expected context fill 11205 from meta.json, got %d", r.Context)
	}
}

func TestRateLimitAndLocalLimitClassification(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

	r429 := MergeResults(Result{}, ParseExportJSON([]byte(export429)), Result{}, "", errors.New("exit 2"))
	if r429.Err() == nil || !r429.RateLimited() {
		t.Fatalf("expected 429 error: %+v", r429)
	}
	win, res, ok := r429.QuotaWindow(now)
	if !ok || win != "5h" || !res.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("429 window: win=%q res=%v ok=%v", win, res, ok)
	}

	rb := MergeResults(Result{}, ParseExportJSON([]byte(exportBudget)), Result{}, "", errors.New("exit 2"))
	win, res, ok = rb.QuotaWindow(now)
	if !ok || win != "cycle" || !res.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("budget window: win=%q res=%v ok=%v", win, res, ok)
	}

	rp := MergeResults(Result{}, ParseExportJSON([]byte(exportPriceLimit)), Result{}, "", errors.New("exit 3"))
	if rp.Err() == nil || rp.RateLimited() {
		t.Fatalf("price_limit is a local cap, not rate limit: %+v", rp)
	}
	if _, _, ok := rp.QuotaWindow(now); ok {
		t.Fatal("local price_limit must not report plan exhausted")
	}

	// 2.22 fallback: no export.json, stderr carries RateLimitError.
	r22 := MergeResults(Result{}, Result{}, Result{}, "Error: Rate limits exceeded. Please wait a moment before trying again.\n", errors.New("exit 1"))
	if r22.Err() == nil || !r22.RateLimited() {
		t.Fatalf("2.22 stderr 429: %+v", r22)
	}
}

func TestVibeCommand31And22(t *testing.T) {
	argv, err := VibeCommand("linux", "/usr/local/bin/vibe", Turn{
		Invite:               "-rm -rf /",
		Folder:               "/repo",
		Model:                "mistral-large-4-0",
		Thinking:             "high",
		OutputDir:            "/tmp/out.dir",
		MaxPrice:             "1.5",
		SupportsModelFlag:    true,
		SupportsOutputDir:    true,
		SupportsThinkingFlag: true,
		Args:                 []string{"--model", "ignored", "--output", "text", "--agent", "lean"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/usr/local/bin/vibe",
		"--prompt", "Instruction: -rm -rf /",
		"--output", "streaming",
		"--auto-approve",
		"--trust",
		"--workdir", "/repo",
		"--model", "mistral-large-4-0",
		"--thinking", "high",
		"--output-dir", "/tmp/out.dir",
		"--max-price", "1.5",
		"--agent", "lean",
	}
	if !slices.Equal(argv, want) {
		t.Fatalf("got  %q\nwant %q", argv, want)
	}

	// Resume turn in 3.1.5 omits --model and --thinking (new sessions only).
	resArgv, err := VibeCommand("linux", "/usr/local/bin/vibe", Turn{
		Invite:               "next step",
		Folder:               "/repo",
		Resumption:           "621d925a-aec2-4cfe-89d7-0eb286c7fa16",
		Model:                "mistral-large-4-0",
		Thinking:             "high",
		OutputDir:            "/tmp/out2.dir",
		SupportsModelFlag:    true,
		SupportsOutputDir:    true,
		SupportsThinkingFlag: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(resArgv, "--model") || slices.Contains(resArgv, "--thinking") {
		t.Fatalf("resume must not pass --model or --thinking: %q", resArgv)
	}
	if !slices.Contains(resArgv, "--resume") || !slices.Contains(resArgv, "--output-dir") {
		t.Fatalf("resume missing expected flags: %q", resArgv)
	}

	// 2.22 fallback omits --model, --thinking, and --output-dir.
	argv22, err := VibeCommand("linux", "/usr/local/bin/vibe", Turn{
		Invite:   "hello",
		Folder:   "/repo",
		Model:    "mistral-medium-3.5",
		Thinking: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(argv22, "--model") || slices.Contains(argv22, "--output-dir") || slices.Contains(argv22, "--thinking") {
		t.Fatalf("2.22 fallback passed unsupported flags: %q", argv22)
	}

	// Invalid model / session / oversized prompt refused.
	if _, err := VibeCommand("linux", "/bin/vibe", Turn{Invite: "x", Folder: "/r", Model: "-bad"}); err == nil {
		t.Fatal("bad model accepted")
	}
	if _, err := VibeCommand("linux", "/bin/vibe", Turn{Invite: "x", Folder: "/r", Resumption: "not-a-uuid"}); err == nil {
		t.Fatal("bad session uuid accepted")
	}
	if _, err := VibeCommand("windows", "vibe.exe", Turn{Invite: strings.Repeat("x", maxPrompt("windows")+1), Folder: `C:\r`}); err == nil {
		t.Fatal("oversized windows prompt accepted")
	}
}

func TestParseConfigModels(t *testing.T) {
	toml := `
active_model = "mistral-medium-3.5"

[[models]]
name = "mistral-large-4-0"
provider = "mistral"
alias = "mistral-large-4-0"
display_name = "Mistral Large 4"
max_context_length = 1048576

[[models]]
name = "mistral-vibe-cli-latest"
provider = "mistral"
alias = "mistral-medium-3.5"
display_name = "Mistral Medium 3.5"
max_context_length = 262144

[[models]]
name = "devstral"
provider = "llamacpp"
alias = "local"
`
	l := ParseConfigModels(toml)
	if len(l) != 2 {
		t.Fatalf("expected 2 mistral models (llamacpp skipped), got %+v", l)
	}
	if l[0].ID != "mistral-large-4-0" || l[0].Default || l[0].Window != 1048576 || l[0].Label != "Mistral Large 4" {
		t.Fatalf("m0: %+v", l[0])
	}
	if l[1].ID != "mistral-medium-3.5" || !l[1].Default || l[1].Window != 262144 {
		t.Fatalf("m1: %+v", l[1])
	}
}

func TestFindSessionInDirMatchesByMessageID(t *testing.T) {
	tmp := t.TempDir()
	now := time.Now()

	// Two sessions in the same folder created at the same time: message_id picks the right one.
	d1 := filepath.Join(tmp, "session_20261129_010000_aaaaaaaa")
	d2 := filepath.Join(tmp, "session_20261129_010001_bbbbbbbb")
	for _, d := range []string{d1, d2} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(d1, "meta.json"), []byte(`{"session_id":"aaaaaaaa-1111-2222-3333-444444444444","environment":{"working_directory":"/work/repo"},"stats":{"steps":1,"context_tokens":5000}}`), 0o600)
	_ = os.WriteFile(filepath.Join(d1, "messages.jsonl"), []byte(`{"role":"assistant","content":"first","message_id":"msg-alpha"}`+"\n"), 0o600)

	_ = os.WriteFile(filepath.Join(d2, "meta.json"), []byte(`{"session_id":"bbbbbbbb-1111-2222-3333-444444444444","environment":{"working_directory":"/work/repo"},"stats":{"steps":2,"context_tokens":9500}}`), 0o600)
	_ = os.WriteFile(filepath.Join(d2, "messages.jsonl"), []byte(`{"role":"assistant","content":"second","message_id":"msg-beta"}`+"\n"), 0o600)

	got := FindSessionInDir(tmp, "/work/repo", now.Add(-time.Second), []string{"msg-alpha"}, nil)
	if got.Session != "aaaaaaaa-1111-2222-3333-444444444444" || got.Context != 5000 {
		t.Fatalf("expected session a by message_id, got %+v", got)
	}
}

type fakeTurn struct {
	done   chan struct{}
	output string
	errs   string
	err    error
}

func (f *fakeTurn) Finished() <-chan struct{}          { return f.done }
func (f *fakeTurn) Result() (string, error)            { <-f.done; return f.output, f.err }
func (f *fakeTurn) Errors() string                     { <-f.done; return f.errs }
func (f *fakeTurn) Active() bool                       { return false }
func (f *fakeTurn) Fingerprint() (int, string, string) { return 0, "", "" }
func (f *fakeTurn) Stop() error                        { return nil }

func TestLaunchResumeContextAndRateLimitLifecycle(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "vibe")
	if err := os.WriteFile(bin, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var seenArgvs [][]string
	turnNum := 0

	a := &Agent{
		conf:        pyjson.New(),
		goos:        "linux",
		home:        filepath.Join(tmp, "home"),
		fileState:   filepath.Join(tmp, "vibe.json"),
		turnsFolder: filepath.Join(tmp, "tours"),
		gitRoot:     func(string) string { return repo },
		workRoot:    func(string) string { return repo },
		candidates:  func() []string { return []string{bin} },
		readCaps:    func(string) cliCaps { return cliCaps{OutputDir: true, ModelFlag: true, ThinkingFlag: true} },
		getenv:      func(string) string { return "" },
		trust:       func(string) bool { return true },
		checked:     func(string) bool { return true },
		declare: func(sig contract.Signal) (contract.Declared, error) {
			return contract.Declared{SessionID: 42, Code: "nipin", Welcome: "Welcome to Odea"}, nil
		},
		convs: map[string]*conversation{},
		byJob: map[string]*conversation{},
	}

	// Helper to find --output-dir value in argv.
	outDirFrom := func(argv []string) string {
		for i := 0; i+1 < len(argv); i++ {
			if argv[i] == "--output-dir" {
				return argv[i+1]
			}
		}
		return ""
	}

	a.start = func(argv []string, folder string, env []string) (currentTurn, error) {
		mu.Lock()
		turnNum++
		n := turnNum
		seenArgvs = append(seenArgvs, append([]string(nil), argv...))
		mu.Unlock()
		dir := outDirFrom(argv)
		done := make(chan struct{})
		close(done)
		switch n {
		case 1:
			_ = os.MkdirAll(filepath.Join(dir, "session"), 0o700)
			_ = os.WriteFile(filepath.Join(dir, "export.json"), []byte(exportOK31), 0o600)
			_ = os.WriteFile(filepath.Join(dir, "session", "meta.json"), []byte(metaOK), 0o600)
			return &fakeTurn{done: done, output: streamOK}, nil
		case 2:
			// Resume turn produces updated session UUID and higher context fill.
			_ = os.MkdirAll(filepath.Join(dir, "session"), 0o700)
			exp2 := strings.ReplaceAll(exportOK31, "621d925a-aec2-4cfe-89d7-0eb286c7fa16", "11111111-2222-3333-4444-555555555555")
			meta2 := strings.ReplaceAll(metaOK, "621d925a-aec2-4cfe-89d7-0eb286c7fa16", "11111111-2222-3333-4444-555555555555")
			meta2 = strings.ReplaceAll(meta2, "11205", "22500")
			_ = os.WriteFile(filepath.Join(dir, "export.json"), []byte(exp2), 0o600)
			_ = os.WriteFile(filepath.Join(dir, "session", "meta.json"), []byte(meta2), 0o600)
			return &fakeTurn{done: done, output: streamOK}, nil
		default:
			_ = os.MkdirAll(dir, 0o700)
			_ = os.WriteFile(filepath.Join(dir, "export.json"), []byte(export429), 0o600)
			return &fakeTurn{done: done, err: errors.New("exit 2")}, nil
		}
	}

	var planEvents []string
	a.OnPlanExhausted(func(provider, window string, _ time.Time, detail string) {
		mu.Lock()
		planEvents = append(planEvents, provider+"/"+window+"/"+detail)
		mu.Unlock()
	})

	launched, err := a.Launch(contract.Launch{
		Folder:      repo,
		Instruction: "Do the task",
		Model:       "mistral-large-4-0",
		Reasoning:   "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	// Verify first turn attached session, recorded tokens & context fill.
	ls, no := a.LocalSession(contract.SessionRef{SessionKey: launched.SessionKey})
	if no != nil || ls == nil {
		t.Fatalf("LocalSession failed: %+v", no)
	}
	ctx, err := a.ReadContext(ls)
	if err != nil || ctx == nil || ctx.Used != 11205 || ctx.Max != mistralWindow1M || ctx.Nature != contract.NatureFill {
		t.Fatalf("context after turn 1: %+v %v", ctx, err)
	}
	mod, _ := a.ReadModel(ls)
	if mod != "mistral-large-4-0" {
		t.Fatalf("model=%q", mod)
	}

	// Open delivery and send a message -> triggers resume turn.
	del, err := a.OpenDelivery(ls, contract.Signal{SessionID: 42, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := del.Deliver("hello from thread", map[string]any{"id": "100", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	// Check acknowledgement and updated context + cumulative tokens.
	entered := del.(contract.Entered).Entered()
	if !slices.Equal(entered, []string{"100"}) {
		t.Fatalf("entered=%v", entered)
	}
	ctx2, _ := a.ReadContext(ls)
	if ctx2 == nil || ctx2.Used != 22500 {
		t.Fatalf("context after turn 2: %+v", ctx2)
	}
	toks, _ := a.ReadTokens(ls)
	if toks == nil || toks.Input != 2*(2483-1200) || toks.Output != 2*54 || toks.CacheRead != 2*1200 || toks.Requests != 4 {
		t.Fatalf("tokens after 2 turns: %+v", toks)
	}

	// Deliver another message -> hits 429 on turn 3, triggers OnPlanExhausted and uses rotated UUID!
	if err := del.Deliver("third turn", map[string]any{"id": "101", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(seenArgvs) != 3 {
		t.Fatalf("expected 3 turns, got %d", len(seenArgvs))
	}
	if !slices.Contains(seenArgvs[1], "621d925a-aec2-4cfe-89d7-0eb286c7fa16") {
		t.Fatalf("turn 2 did not resume turn 1 uuid: %q", seenArgvs[1])
	}
	if !slices.Contains(seenArgvs[2], "11111111-2222-3333-4444-555555555555") {
		t.Fatalf("turn 3 did not resume rotated turn 2 uuid: %q", seenArgvs[2])
	}
	if len(planEvents) != 1 || !strings.HasPrefix(planEvents[0], "mistral/5h/") {
		t.Fatalf("expected mistral 429 plan event, got %v", planEvents)
	}

	// Terminate cleanly.
	msg, err := a.Terminate(map[string]any{"job": launched.Job, "session_key": launched.SessionKey})
	if err != nil || !strings.Contains(msg, "will not resume") {
		t.Fatalf("terminate: %q %v", msg, err)
	}
}

func TestDefaultModelsWindowsFollowTheKnownTable(t *testing.T) {
	want := map[string]int{
		"mistral-large-4-0":  1_048_576,
		"mistral-5-0-flash":  1_048_576,
		"mistral-5-0-nano":   1_048_576,
		"mistral-medium-3.5": 262_144,
	}
	got := DefaultModels()
	if len(got) != len(want) {
		t.Fatalf("DefaultModels() = %+v, want %d models", got, len(want))
	}
	defaults := 0
	for _, m := range got {
		if m.Window != want[m.ID] {
			t.Errorf("%s window = %d, want %d", m.ID, m.Window, want[m.ID])
		}
		if m.Default {
			defaults++
		}
	}
	if defaults != 1 || !got[0].Default {
		t.Fatalf("exactly the first model must be the default: %+v", got)
	}
}

func TestFallbackWindowForModel(t *testing.T) {
	for id, want := range map[string]int{
		"mistral-large-4-0":       mistralWindow1M,
		" Mistral-5-0-Flash ":     mistralWindow1M,
		"mistral-5-flash":         mistralWindow1M,
		"mistral-5-0-nano":        mistralWindow1M,
		"mistral-medium-3.5":      mistralWindow256K,
		"devstral-2":              mistralWindow256K,
		"mistral-vibe-cli-latest": mistralWindow256K,
	} {
		if got := fallbackWindowForModel(id); got != want {
			t.Errorf("fallbackWindowForModel(%q) = %d, want %d", id, got, want)
		}
	}
}
