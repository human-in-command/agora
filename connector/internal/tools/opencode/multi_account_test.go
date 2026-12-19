package opencode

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
	"agora/connector/internal/turnwatch"
)

type fakeTurn struct {
	output string
	errs   string
	err    error
	done   chan struct{}
}

func newFakeTurn(output string, err error) *fakeTurn {
	done := make(chan struct{})
	close(done)
	return &fakeTurn{output: output, err: err, done: done}
}

func (f *fakeTurn) Finished() <-chan struct{}          { return f.done }
func (f *fakeTurn) Result() (string, error)            { return f.output, f.err }
func (f *fakeTurn) Errors() string                     { return f.errs }
func (f *fakeTurn) Active() bool                       { return false }
func (f *fakeTurn) Fingerprint() (int, string, string) { return 0, "", "" }
func (f *fakeTurn) Stop() error                        { return nil }

const zenVerbose = `opencode/zen-free
{
  "id": "zen-free",
  "name": "OpenCode Zen Free",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 200000},
  "capabilities": {"toolcall": true}
}
`

func TestSupportsParallelAccountsAndMultiAccountCatalog(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}

	var calls []string
	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Candidates = func() []string { return []string{bin} }
	a.readModels = func(_ string, provider string) (string, error) {
		calls = append(calls, provider)
		switch provider {
		case "opencode":
			return zenVerbose, nil
		case "openrouter":
			return verbose + routerVerbose, nil
		default:
			return "", nil
		}
	}

	if !a.SupportsParallelAccounts() {
		t.Fatal("opencode must declare SupportsParallelAccounts() == true")
	}
	if !contract.ToolSupportsParallelAccounts(a) {
		t.Fatal("contract.ToolSupportsParallelAccounts(opencode) must be true")
	}

	zenModels := a.CatalogModelsFor("opencode")
	orModels := a.CatalogModelsFor("openrouter")
	if len(zenModels) != 1 || zenModels[0].ID != "opencode/zen-free" {
		t.Fatalf("opencode catalog = %+v", zenModels)
	}
	if len(orModels) == 0 || !strings.HasPrefix(orModels[0].ID, "openrouter/") {
		t.Fatalf("openrouter catalog = %+v", orModels)
	}

	// Second reads hit per-provider caches without clobbering each other.
	_ = a.CatalogModelsFor("opencode")
	_ = a.CatalogModelsFor("openrouter")
	if len(calls) != 2 {
		t.Fatalf("expected 2 CLI calls (one per provider), got %v", calls)
	}

	// windowOf resolves models across all cached providers.
	if w := a.windowOf("opencode/zen-free"); w != 200000 {
		t.Fatalf("windowOf(opencode/zen-free) = %d, want 200000", w)
	}
	if w := a.windowOf(FreeRouter); w != 200000 {
		t.Fatalf("windowOf(FreeRouter) = %d, want 200000", w)
	}
}

func TestParallelMultiAccountLaunchesWithoutInterference(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	launchedArgs := map[string][]string{}
	var nextSID int64 = 100

	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Goos = "linux"
	a.Home = filepath.Join(tmp, "home")
	a.FileState = filepath.Join(tmp, "state", "opencode.json")
	a.TurnsFolder = filepath.Join(tmp, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.OffService = func(cmd []string, _ string) []string { return cmd }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.Declare = func(sig contract.Signal) (contract.Declared, error) {
		mu.Lock()
		nextSID++
		sid := nextSID
		mu.Unlock()
		return contract.Declared{SessionID: sid, Code: sig.Key, Welcome: "welcome"}, nil
	}
	a.Start = func(argv []string, _ string, _ []string) (currentTurn, error) {
		modelArg := ""
		for i := 0; i+1 < len(argv); i++ {
			if argv[i] == "--model" {
				modelArg = argv[i+1]
				break
			}
		}
		mu.Lock()
		launchedArgs[modelArg] = append([]string(nil), argv...)
		mu.Unlock()
		return newFakeTurn(outputOK, nil), nil
	}

	launches := []contract.Launch{
		{
			Folder:      repo,
			Repository:  "demo",
			Name:        "zen-worker",
			Instruction: "run on zen",
			Provider:    "opencode",
			AccountKey:  "opencode:zen:free",
			AccountType: "subscription",
			Model:       "opencode/zen-free",
		},
		{
			Folder:      repo,
			Repository:  "demo",
			Name:        "or-worker",
			Instruction: "run on openrouter",
			Provider:    "openrouter",
			AccountKey:  "openrouter:key:abc123",
			AccountType: "subscription",
			Model:       FreeRouter,
		},
		{
			Folder:      repo,
			Repository:  "demo",
			Name:        "local-worker",
			Instruction: "run on local",
			Provider:    "local",
			AccountKey:  "local:local:1234abcd",
			AccountType: "local",
			Model:       "coder-32b", // normalized to local/coder-32b
		},
	}

	var wg sync.WaitGroup
	errs := make(chan error, len(launches))
	jobs := make(chan string, len(launches))
	for _, l := range launches {
		l := l
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := a.Launch(l)
			if err != nil {
				errs <- err
				return
			}
			jobs <- res.Job
		}()
	}
	wg.Wait()
	close(errs)
	close(jobs)
	for err := range errs {
		t.Fatalf("parallel Launch failed: %v", err)
	}
	seenJobs := map[string]bool{}
	for job := range jobs {
		seenJobs[job] = true
	}
	if len(seenJobs) != len(launches) {
		t.Fatalf("expected %d distinct jobs, got %v", len(launches), seenJobs)
	}
	a.Jobs.Wait()

	wantModels := []string{"opencode/zen-free", FreeRouter, "local/coder-32b"}
	for _, m := range wantModels {
		argv, ok := launchedArgs[m]
		if !ok {
			t.Fatalf("missing launch for --model %s; got %v", m, launchedArgs)
		}
		if !slices.Contains(argv, "--model") || !slices.Contains(argv, m) {
			t.Fatalf("argv for %s missing --model flag: %q", m, argv)
		}
	}

	// Verify each conversation retains its own provider and account metadata.
	seenAccounts := map[string]string{}
	a.Mu.Lock()
	for _, c := range a.Convs {
		seenAccounts[c.AccountKey] = c.Provider + "|" + c.AccountType + "|" + c.Model
	}
	a.Mu.Unlock()
	if seenAccounts["opencode:zen:free"] != "opencode|subscription|opencode/zen-free" {
		t.Fatalf("zen conversation metadata mismatch: %q", seenAccounts["opencode:zen:free"])
	}
	if seenAccounts["openrouter:key:abc123"] != "openrouter|subscription|"+FreeRouter {
		t.Fatalf("openrouter conversation metadata mismatch: %q", seenAccounts["openrouter:key:abc123"])
	}
	if seenAccounts["local:local:1234abcd"] != "local|local|local/coder-32b" {
		t.Fatalf("local conversation metadata mismatch: %q", seenAccounts["local:local:1234abcd"])
	}
}

func TestColdStartMarginAnd503ShortBackoffDistinctFrom429(t *testing.T) {
	// 1. Pure Result classification and RetryDelay checks.
	out503 := `{"type":"error","sessionID":"ses_111111111111","error":{"name":"APIError","data":{"message":"Service Unavailable: model is loading","statusCode":503,"responseHeaders":{"Retry-After":"7"}}}}` + "\n"
	out502 := `{"type":"error","sessionID":"ses_111111111111","error":{"name":"APIError","data":{"message":"Bad Gateway","statusCode":502}}}` + "\n"

	r503 := ParseOutput(out503)
	if !r503.TransientUnavailable() || r503.RateLimited() {
		t.Fatalf("503 must be TransientUnavailable and not RateLimited: %+v", r503)
	}
	if r503.RetryAfter != 7*time.Second || r503.RetryDelay(1) != 7*time.Second {
		t.Fatalf("503 Retry-After = %v, RetryDelay = %v, want 7s", r503.RetryAfter, r503.RetryDelay(1))
	}

	r502 := ParseOutput(out502)
	if !r502.TransientUnavailable() || r502.RateLimited() {
		t.Fatalf("502 must be TransientUnavailable and not RateLimited: %+v", r502)
	}
	if d1, d2 := r502.RetryDelay(1), r502.RetryDelay(2); d1 != 5*time.Second || d2 != 10*time.Second {
		t.Fatalf("502 short backoff = (%v, %v), want (5s, 10s)", d1, d2)
	}

	rDaily := ParseOutput(outputDaily)
	if _, w, _, _, ok := quotaReport(nil, rDaily.RateLimited(), rDaily.ErrMessage, time.Now()); rDaily.TransientUnavailable() || !rDaily.RateLimited() || !ok || w != "jour" {
		t.Fatalf("daily 429 must be RateLimited with a daily window and not TransientUnavailable: %+v", rDaily)
	}

	// 2. End-to-end cold-start retry on first turn: 503 with Retry-After: 5s,
	// retried within ColdStartMargin (60s), succeeds on attempt 2, and never
	// triggers OnPlanExhausted.
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	attempts := 0
	var sleeps []time.Duration
	var exhaustedReports []string
	now := time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC)

	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Goos = "linux"
	a.Home = filepath.Join(tmp, "home")
	a.FileState = filepath.Join(tmp, "state", "opencode.json")
	a.TurnsFolder = filepath.Join(tmp, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.OffService = func(cmd []string, _ string) []string { return cmd }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.now = func() time.Time { return now }
	a.sleep = func(d time.Duration) {
		mu.Lock()
		sleeps = append(sleeps, d)
		now = now.Add(d)
		mu.Unlock()
	}
	a.Declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 42, Code: "cold", Welcome: "welcome"}, nil
	}
	briefAckedAtStart := map[string]bool{}
	a.Start = func(_ []string, _ string, _ []string) (currentTurn, error) {
		mu.Lock()
		for k := range a.Convs {
			// the turn is running: the brief must already be delivered, or a delivery
			// right now would hand it to the session a second time
			briefAckedAtStart[k] = turnspine.AlreadyAcked(&a.Core, k, "197746")
		}
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			return newFakeTurn(out503, nil), nil
		}
		return newFakeTurn(outputOK, nil), nil
	}
	a.OnPlanExhausted(func(provider, window string, _ time.Time, _ string) {
		mu.Lock()
		exhaustedReports = append(exhaustedReports, provider+":"+window)
		mu.Unlock()
	})

	res, err := a.Launch(contract.Launch{
		BriefMsg:        197746,
		Folder:          repo,
		Repository:      "demo",
		Name:            "cold-local",
		Instruction:     "warm up",
		Provider:        "local",
		AccountKey:      "local:local:cold1",
		AccountType:     "local",
		Model:           "local/coder-32b",
		ColdStartMargin: 60 * time.Second,
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	a.Jobs.Wait()

	// The brief the launch prompt carried is delivered by it: acknowledged before the turn
	// started, a later delivery is dropped; the "joined" line (not in the prompt) stays queued.
	if !briefAckedAtStart[res.Job] {
		t.Fatal("the brief must be acknowledged BEFORE the turn starts")
	}
	if _, err := turnspine.OpenDelivery(&a.Core, a, &contract.LocalSession{Key: res.Job}, contract.Signal{}); err != nil {
		t.Fatal(err)
	}
	q, ok := a.Queues.ByKey(res.Job).(*turnspine.Queue[*conversation])
	if !ok {
		t.Fatal("no queue for the launched session")
	}
	q.SetAfterFunc(func(time.Duration, func()) *time.Timer { return nil })
	a.PrepareTurn = func(string, []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
		return turnspine.TurnPrep[*conversation]{}, turnspine.TurnWaiting, false
	}
	_ = q.Deliver("the brief", map[string]any{"id": "197746"})
	_ = q.Deliver("joined", map[string]any{"id": "197749"})
	if q.Pending() != 1 {
		t.Fatalf("the brief is dropped, joined waits: pending=%d", q.Pending())
	}

	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2 (1 transient 503 + 1 success)", attempts)
	}
	if len(sleeps) != 1 || sleeps[0] != 7*time.Second {
		t.Fatalf("sleeps = %v, want [7s] honoring Retry-After", sleeps)
	}
	if len(exhaustedReports) != 0 {
		t.Fatalf("503 during cold start must never report out-of-credit, got %v", exhaustedReports)
	}

	// 3. Verify 429 daily pause reports the conversation's own provider (not hardcoded openrouter).
	turnspine.ReportQuota(&a.Core, &conversation{Record: turnspine.Record{Provider: "opencode", Model: "opencode/zen-free"}},
		turnspine.Facts{RateLimited: rDaily.RateLimited(), ErrMessage: rDaily.ErrMessage})
	if len(exhaustedReports) != 1 || exhaustedReports[0] != "opencode:jour" {
		t.Fatalf("daily 429 report = %v, want [opencode:jour]", exhaustedReports)
	}
}

func TestResume503ReportsTurnFailureAndEscalatesBackoff(t *testing.T) {
	out503 := `{"type":"error","sessionID":"ses_503loop","error":{"name":"APIError","data":{"message":"Service Unavailable","statusCode":503}}}` + "\n"

	// Sustained 503 backoff starts short (5s, 10s, 20s) and escalates up to 10m.
	r503 := ParseOutput(out503)
	if d1, d2, d8 := r503.RetryDelay(1), r503.RetryDelay(2), r503.RetryDelay(8); d1 != 5*time.Second || d2 != 10*time.Second || d8 != 10*time.Minute {
		t.Fatalf("503 backoff = (%v, %v, %v), want (5s, 10s, 10m)", d1, d2, d8)
	}

	tmp := t.TempDir()
	bin := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	var turnEvents []contract.TurnResult
	var exhaustedReports []string
	conv := &conversation{
		Record: turnspine.Record{
			Key: "k503", Job: "k503", Folder: repo, Role: "worker",
			SID: 77, Code: "c503", Model: "opencode/zen-free", Provider: "opencode",
		},
		Conversation: "ses_503loop",
	}
	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Goos = "linux"
	a.Home = filepath.Join(tmp, "home")
	a.FileState = filepath.Join(tmp, "state", "opencode.json")
	a.TurnsFolder = filepath.Join(tmp, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.OffService = func(cmd []string, _ string) []string { return cmd }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.Convs["k503"] = conv
	a.ByJob["k503"] = conv
	a.Start = func(_ []string, _ string, _ []string) (currentTurn, error) {
		return newFakeTurn(out503, nil), nil
	}
	a.OnTurn(func(r contract.TurnResult) {
		turnEvents = append(turnEvents, r)
	})
	a.OnPlanExhausted(func(provider, window string, _ time.Time, _ string) {
		exhaustedReports = append(exhaustedReports, provider+":"+window)
	})

	for attempt := 1; attempt <= 3; attempt++ {
		r := a.RunBatch("k503", []entry{{ID: "m1", Text: "ping"}})
		if r.Outcome != turnspine.TurnFailed {
			t.Fatalf("attempt %d: outcome = %d, want TurnFailed", attempt, r.Outcome)
		}
	}
	if len(turnEvents) != 3 {
		t.Fatalf("503 resume turns reported %d TurnFailed events, want 3 so connector alerts Odea", len(turnEvents))
	}
	for i, ev := range turnEvents {
		if ev.Key != "k503" || ev.First || ev.Cause == "" {
			t.Fatalf("event %d = %+v, want non-first failure for k503 with cause", i, ev)
		}
	}
	if len(exhaustedReports) != 0 {
		t.Fatalf("503 resume turns must not report out-of-credit, got %v", exhaustedReports)
	}

	// Readopted persisted resume turn failing with 503 also reports TurnFailed.
	a.renderPersistedResume(conv, &persistedTurn{Messages: []string{"m1"}}, out503, "")
	if len(turnEvents) != 4 {
		t.Fatalf("readopted 503 resume turn events = %d, want 4", len(turnEvents))
	}
}

// TestWithdrawnModelGivesUpAtOnce: the real 404 sentence, replayed through a
// wake-up, a first turn and a readopted resume — each gives up at once
// (TurnGaveUp outcome / gave-up event); the wake-up's batch is dropped, one
// attempt, no second one.
func TestWithdrawnModelGivesUpAtOnce(t *testing.T) {
	outGone := `{"type":"error","sessionID":"ses_gone0042","error":{"name":"APIError","data":{"message":"Not Found: The requested model demo/some-1.1:free does not exist. Please use an exact model id as listed on the provider's page (HTTP 404)","statusCode":404}}}` + "\n"

	tmp := t.TempDir()
	bin := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	var turnEvents []contract.TurnResult
	conv := &conversation{
		Record: turnspine.Record{
			Key: "kgone", Job: "kgone", Folder: repo, Role: "worker",
			SID: 42, Code: "cgone", Model: "demo/some-1.1:free", Provider: "opencode",
		},
		Conversation: "ses_gone0042",
	}
	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Goos = "linux"
	a.Home = filepath.Join(tmp, "home")
	a.FileState = filepath.Join(tmp, "state", "opencode.json")
	a.TurnsFolder = filepath.Join(tmp, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.OffService = func(cmd []string, _ string) []string { return cmd }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.Convs["kgone"] = conv
	a.ByJob["kgone"] = conv
	a.Start = func(_ []string, _ string, _ []string) (currentTurn, error) {
		return newFakeTurn(outGone, nil), nil
	}
	a.OnTurn(func(r contract.TurnResult) {
		turnEvents = append(turnEvents, r)
	})

	// a wake-up: one attempt, the batch is dropped (TurnGaveUp), no requeue
	r := a.RunBatch("kgone", []entry{{ID: "m1", Text: "ping"}})
	if r.Outcome != turnspine.TurnGaveUp || r.RetryAfter != 0 {
		t.Fatalf("wake-up on a withdrawn model: outcome=%d retryAfter=%v, want TurnGaveUp/0 (batch dropped, no second attempt)", r.Outcome, r.RetryAfter)
	}
	if len(turnEvents) != 1 || !turnEvents[0].GaveUp || turnEvents[0].First || turnEvents[0].Key != "kgone" {
		t.Fatalf("wake-up events = %+v, want one gave-up non-first event for kgone", turnEvents)
	}

	// the first turn of a launch: gave up too, even with a conversation to resume
	a.renderFirstTurn(conv, outGone, errors.New("exit status 1"), "", time.Now())
	if len(turnEvents) != 2 || !turnEvents[1].GaveUp || !turnEvents[1].First {
		t.Fatalf("first-turn event = %+v, want one gave-up first event", turnEvents[1])
	}

	// readopted after a connector restart: reported as gave up, not as a retried failure
	a.renderPersistedResume(conv, &persistedTurn{Messages: []string{"m1"}}, outGone, "")
	if len(turnEvents) != 3 || !turnEvents[2].GaveUp || turnEvents[2].First {
		t.Fatalf("readopted event = %+v, want one gave-up non-first event", turnEvents[2])
	}
}

// TestBareNotFoundGivesUpAtOnce: the free endpoint sometimes answers a bare
// "AI_APICallError: Not Found" with no model name. refusalLine reads that
// stream-error line as the model endpoint's 404 (the one local rule — the
// shared classifier rightly refuses a bare "not found"), stopEvent writes
// "model does not exist: …", and the base's shared classification ends the
// turn as TurnGaveUp — on a wake-up and on a first turn alike.
func TestBareNotFoundGivesUpAtOnce(t *testing.T) {
	line := logLine("false", "AI_APICallError: Not Found")
	reason, verdict := refusalLine(line)
	if verdict != turnwatch.Stop {
		t.Fatalf("refusalLine(%q) = %v, want Stop", line, verdict)
	}
	out := stopEvent(reason)

	tmp := t.TempDir()
	bin := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	var turnEvents []contract.TurnResult
	conv := &conversation{
		Record: turnspine.Record{
			Key: "kbare", Job: "kbare", Folder: repo, Role: "worker",
			SID: 42, Code: "cbare", Model: "demo/some-1.1:free", Provider: "opencode",
		},
		Conversation: "ses_bare0042",
	}
	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Goos = "linux"
	a.Home = filepath.Join(tmp, "home")
	a.FileState = filepath.Join(tmp, "state", "opencode.json")
	a.TurnsFolder = filepath.Join(tmp, "tours")
	a.Candidates = func() []string { return []string{bin} }
	a.GitRoot = func(string) string { return repo }
	a.WorkRoot = func(string) string { return repo }
	a.OffService = func(cmd []string, _ string) []string { return cmd }
	a.Trust = func(string) bool { return true }
	a.Checked = func(string) bool { return true }
	a.Convs["kbare"] = conv
	a.ByJob["kbare"] = conv
	a.Start = func(_ []string, _ string, _ []string) (currentTurn, error) {
		return newFakeTurn(out, nil), nil
	}
	a.OnTurn(func(r contract.TurnResult) {
		turnEvents = append(turnEvents, r)
	})

	// a wake-up: the batch is dropped (TurnGaveUp), one gave-up event
	r := a.RunBatch("kbare", []entry{{ID: "m1", Text: "ping"}})
	if r.Outcome != turnspine.TurnGaveUp {
		t.Fatalf("wake-up on the bare 404: outcome=%d, want TurnGaveUp", r.Outcome)
	}
	if len(turnEvents) != 1 || !turnEvents[0].GaveUp || turnEvents[0].First || turnEvents[0].Key != "kbare" {
		t.Fatalf("wake-up events = %+v, want one gave-up non-first event for kbare", turnEvents)
	}

	// the first turn of a launch: gave up too
	a.renderFirstTurn(conv, out, errors.New("exit status 1"), "", time.Now())
	if len(turnEvents) != 2 || !turnEvents[1].GaveUp || !turnEvents[1].First {
		t.Fatalf("first-turn event = %+v, want one gave-up first event", turnEvents[1])
	}
}
