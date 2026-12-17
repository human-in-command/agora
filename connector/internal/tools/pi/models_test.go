package pi

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/opencode"
	"agora/connector/internal/tools/turnspine"
)

func TestModelAllowed(t *testing.T) {
	t.Parallel()
	ok := []string{
		"openrouter/google/gemma-4-26b-a4b-it:free", // zero-cost on a free account
		"openrouter/openrouter/free",                // the Free Models Router
		"kilo/glm-5.3:free",
		"local/qwen4-35b-a3b",
		"mistral/codestral-2508",
	}
	for _, m := range ok {
		if err := ModelAllowed(m); err != nil {
			t.Errorf("ModelAllowed(%q) = %v, want nil", m, err)
		}
	}
	refused := []string{
		"openrouter/~anthropic/claude-fable-latest", // paid model on the free account
		"kilo/some-paid-model",
		"requesty/not-whitelisted",
		"no-slash",
		"-bad/x",
		"",
	}
	for _, m := range refused {
		if err := ModelAllowed(m); err == nil {
			t.Errorf("ModelAllowed(%q) = nil, want refusal", m)
		}
	}
}

// The zero-cost rule is the one OpenCode holds — shared, not copied.
func TestFreeRuleIsSharedWithOpenCode(t *testing.T) {
	t.Parallel()
	if !opencode.FreeRuleModel("openrouter", "openrouter/google/gemma-4-26b-a4b-it:free") {
		t.Fatal("shared rule must accept an OpenRouter :free model")
	}
	if opencode.FreeRuleModel("openrouter", "openrouter/paid") {
		t.Fatal("shared rule must refuse a paid OpenRouter model")
	}
	if !opencode.FreeRuleModel("local", "local/anything") {
		t.Fatal("no rule outside the zero-cost providers")
	}
}

func TestParseModelsRecord(t *testing.T) {
	t.Parallel()
	models, err := ParseModelsRecord([]byte(loadFixture(t, "models_record.json")))
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 6 {
		t.Fatalf("models: %d", len(models))
	}
	var orFree int
	for _, m := range models {
		if m.Provider == "openrouter" && strings.HasSuffix(m.ID, ":free") {
			orFree++
		}
	}
	if orFree != 3 {
		t.Fatalf("openrouter :free models: %d", orFree)
	}
}

// testAgent: an adapter with the replaceable reads faked, no machine calls.
func testAgent(t *testing.T) *Agent {
	t.Helper()
	a := &Agent{
		Core:        turnspine.NewCore[*conversation](Tool, nil, pyjson.New(), func(string) {}),
		sessionsDir: t.TempDir(),
	}
	a.wire()
	a.Goos = "linux"
	a.Home = "/home/tester"
	a.TurnsFolder = t.TempDir()
	a.FileState = t.TempDir() + "/pi.json"
	a.KeyRe = KeyRe
	bin := filepath.Join(t.TempDir(), "pi")
	// placeholder only: the tests fake the launch, nothing ever executes it
	if err := os.WriteFile(bin, []byte("fake pi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.Candidates = func() []string { return []string{bin} }
	a.queryModels = func(bin string, env []string) ([]verboseModel, error) {
		return ParseModelsRecord([]byte(loadFixture(t, "models_record.json")))
	}
	a.readAuth = func() map[string]bool { return map[string]bool{"openrouter": true} }
	a.getenv = func(k string) string { return "" }
	return a
}

func TestCatalogModelsForReadableProvider(t *testing.T) {
	t.Parallel()
	a := testAgent(t)
	cat := a.CatalogModelsFor("openrouter")
	if len(cat) != 3 {
		t.Fatalf("catalog: %+v (the paid model is held out by the free rule)", cat)
	}
	for _, m := range cat {
		if !strings.HasSuffix(m.ID, ":free") || !strings.HasPrefix(m.ID, "openrouter/") {
			t.Errorf("unexpected id %q", m.ID)
		}
		if m.Window != 262144 {
			t.Errorf("window of %q: %d", m.ID, m.Window)
		}
	}
	if w := a.windowOf("openrouter/google/gemma-4-26b-a4b-it:free"); w != 262144 {
		t.Errorf("windowOf: %d", w)
	}
}

func TestCatalogModelsForUnreadableProvider(t *testing.T) {
	t.Parallel()
	a := testAgent(t)
	// mistral has no credential readable by Pi here (no auth.json entry, no
	// env var): no catalog — the account is not usable by Pi, with that reason
	if cat := a.CatalogModelsFor("mistral"); cat != nil {
		t.Fatalf("expected no catalog for a provider Pi cannot authenticate, got %+v", cat)
	}
	// the env var makes it readable
	a.getenv = func(k string) string {
		if k == "MISTRAL_API_KEY" {
			return "set"
		}
		return ""
	}
	if cat := a.CatalogModelsFor("mistral"); len(cat) != 2 {
		t.Fatalf("catalog with env key: %+v", cat)
	}
}

func TestWireAccountProvider(t *testing.T) {
	t.Parallel()
	a := testAgent(t)
	a.WireAccountProvider("OpenRouter ")
	cat := a.CatalogModels()
	if len(cat) != 3 || cat[0].ID[:11] != "openrouter/" {
		t.Fatalf("CatalogModels follows the wired provider: %+v", cat)
	}
}

// The catalog query runs outside the lock, one at a time; while it runs, the
// previous list is served — a slow Pi must not hold the readers (windowOf).
func TestAllModelsServesPreviousListWhileQuerying(t *testing.T) {
	t.Parallel()
	a := testAgent(t)
	bin := a.binary("")
	st, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	prev := []verboseModel{{ID: "old", Provider: "openrouter", ContextWindow: 1}}
	a.mmu.Lock()
	// a stale-but-ok cache: the next read must query again
	a.cache = modelsCache{binary: bin, modTime: st.ModTime(), triedAt: time.Now().Add(-modelsFreshness - time.Minute), models: prev, ok: true}
	a.mmu.Unlock()
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	a.queryModels = func(string, []string) ([]verboseModel, error) {
		calls.Add(1)
		close(started)
		<-release
		return []verboseModel{{ID: "new", Provider: "openrouter", ContextWindow: 2}}, nil
	}
	done := make(chan []verboseModel, 1)
	go func() { done <- a.allModels() }()
	<-started // the query is in flight
	if got := a.allModels(); len(got) != 1 || got[0].ID != "old" {
		t.Fatalf("while a query runs, the previous list is served at once: %+v", got)
	}
	close(release)
	if fresh := <-done; len(fresh) != 1 || fresh[0].ID != "new" {
		t.Fatalf("the querying caller gets the fresh list: %+v", fresh)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("one query at a time: %d calls", n)
	}
	if again := a.allModels(); len(again) != 1 || again[0].ID != "new" || calls.Load() != 1 {
		t.Fatalf("after the query the cache serves the fresh list, no new query: %+v calls=%d", again, calls.Load())
	}
}

func TestAgentDirFromEnv(t *testing.T) {
	t.Parallel()
	a := testAgent(t)
	a.getenv = func(k string) string {
		if k == "PI_CODING_AGENT_DIR" {
			return "/custom/pi"
		}
		return ""
	}
	if d := a.agentDir(); d != "/custom/pi" {
		t.Fatalf("agentDir: %q", d)
	}
	a.getenv = func(string) string { return "" }
	if d := a.agentDir(); d != "/home/tester/.pi/agent" {
		t.Fatalf("default agentDir: %q", d)
	}
}

func TestReadAuthProvidersKeysOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/auth.json", []byte(`{"openrouter":{"type":"api_key","key":"secret-value"},"google":{"type":"oauth"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := testAgent(t)
	a.Home = dir // agentDir() = <home>/.pi/agent — write there instead
	piDir := dir + "/.pi/agent"
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(piDir+"/auth.json", []byte(`{"openrouter":{"type":"api_key","key":"secret-value"},"google":{"type":"oauth"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := a.readAuthProviders()
	if !got["openrouter"] || !got["google"] || len(got) != 2 {
		t.Fatalf("auth providers (keys only): %v", got)
	}
}
