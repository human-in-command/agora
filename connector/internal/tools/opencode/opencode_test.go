package opencode

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

// Outputs measured on OpenCode 1.19.6 (`opencode run --format json`), shortened.
const outputOK = `{"type":"step_start","timestamp":1,"sessionID":"ses_ddb8e0868ffeBclhD2W7x4zASZ","part":{"type":"step-start"}}
{"type":"text","timestamp":2,"sessionID":"ses_ddb8e0868ffeBclhD2W7x4zASZ","part":{"type":"text","text":"pong"}}
{"type":"step_finish","timestamp":3,"sessionID":"ses_ddb8e0868ffeBclhD2W7x4zASZ","part":{"type":"step-finish","reason":"stop","tokens":{"total":11205,"input":2483,"output":4,"reasoning":46,"cache":{"write":0,"read":8672}},"cost":0}}
`

const output429 = `{"type":"error","timestamp":1,"sessionID":"ses_ddb8f4e8cffeaC2ufxoX4aMJfp","error":{"name":"APIError","data":{"message":"[Google AI Studio] google/gemma-4-31b-it:free is temporarily rate-limited upstream. Please retry shortly","statusCode":429,"isRetryable":true}}}
`

const outputDaily = `{"type":"error","timestamp":1,"sessionID":"ses_ddb8f4e8cffeaC2ufxoX4aMJfp","error":{"name":"APIError","data":{"message":"Rate limit exceeded: free-models-per-day. Add 10 credits to unlock 1000 free model requests per day","statusCode":429}}}
`

func TestParseOutputRendered(t *testing.T) {
	r := ParseOutput("cut line\n" + outputOK)
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if r.Session != "ses_ddb8e0868ffeBclhD2W7x4zASZ" || r.Text != "pong" || r.Steps != 1 {
		t.Fatalf("%+v", r)
	}
	if r.Context != 11205 || r.Usage.Input != 2483 || r.Usage.Output != 50 || r.Usage.CacheRead != 8672 || r.Usage.Requests != 1 {
		t.Fatalf("usage %+v context %d", r.Usage, r.Context)
	}
}

func TestParseOutputTwoStepsKeepsLastContext(t *testing.T) {
	two := strings.Replace(outputOK, `"total":11205`, `"total":9000`, 1) + outputOK
	r := ParseOutput(two)
	if r.Steps != 2 || r.Context != 11205 || r.Usage.Input != 2*2483 || r.Usage.Requests != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestRateLimits(t *testing.T) {
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	up := ParseOutput(output429)
	if up.Err() == nil || !up.RateLimited() || up.Session == "" {
		t.Fatalf("upstream: %+v", up)
	}
	if _, _, _, _, report := quotaReport(nil, up.RateLimited(), up.ErrMessage, now); report {
		t.Fatalf("upstream busy model must not be reported: %+v", up)
	}

	busy := ParseOutput(`{"type":"error","timestamp":1,"sessionID":"ses_ddb8f4e8cffeaC2ufxoX4aMJfp","error":{"name":"APIError","data":{"message":"Model is busy, please try again shortly","statusCode":429}}}` + "\n")
	if _, _, _, _, report := quotaReport(nil, busy.RateLimited(), busy.ErrMessage, now); report {
		t.Fatalf("busy model must not be reported: %+v", busy)
	}

	day := ParseOutput(outputDaily)
	if !day.RateLimited() {
		t.Fatalf("daily: %+v", day)
	}
	if _, w, resumed, _, report := quotaReport(nil, day.RateLimited(), day.ErrMessage, now); !report || w != "jour" || !resumed.Equal(NextUTCMidnight(now)) {
		t.Fatalf("daily quotaReport: w=%q resumed=%v report=%v", w, resumed, report)
	}

	// Non-daily 429 quota/credit refusals must be reported.
	quota429 := ParseOutput(`{"type":"error","timestamp":1,"sessionID":"ses_ddb8f4e8cffeaC2ufxoX4aMJfp","error":{"name":"APIError","data":{"message":"Quota exceeded for organization","statusCode":429}}}` + "\n")
	if _, w, _, _, report := quotaReport(nil, quota429.RateLimited(), quota429.ErrMessage, now); !report || w != "5h" {
		t.Fatalf("quota 429: w=%q report=%v", w, report)
	}

	credit429 := ParseOutput(`{"type":"error","timestamp":1,"sessionID":"ses_ddb8f4e8cffeaC2ufxoX4aMJfp","error":{"name":"APIError","data":{"message":"Key limit exceeded: insufficient credits","statusCode":429}}}` + "\n")
	if _, w, _, _, report := quotaReport(nil, credit429.RateLimited(), credit429.ErrMessage, now); !report || w != "cycle" {
		t.Fatalf("credit 429: w=%q report=%v", w, report)
	}

	// End-to-end through the base: ReportQuota calls the wired QuotaReport
	// hook and then the OnPlan callback.
	a := newTestAgent()
	var reports []string
	a.OnPlanExhausted(func(provider, window string, _ time.Time, _ string) {
		reports = append(reports, provider+":"+window)
	})
	conv := &conversation{Record: turnspine.Record{Provider: FreeProvider}}
	for _, r := range []Result{up, busy, day, quota429, credit429} {
		turnspine.ReportQuota(&a.Core, conv, turnspine.Facts{RateLimited: r.RateLimited(), ErrMessage: r.ErrMessage})
	}
	wantReports := []string{FreeProvider + ":jour", FreeProvider + ":5h", FreeProvider + ":cycle"}
	if !slices.Equal(reports, wantReports) {
		t.Fatalf("ReportQuota calls = %v, want %v", reports, wantReports)
	}

	if ParseOutput("").Err() == nil {
		t.Fatal("an empty output is not a rendered turn")
	}
}

func TestModelAllowed(t *testing.T) {
	for _, ok := range []string{"openrouter/nvidia/nemotron-3.5-super-vl:free", "groq/llama-4-scout"} {
		if err := ModelAllowed(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, no := range []string{"openrouter/openai/gpt-4o-mini", "openrouter/x:freebie", "gpt-4o", "", "-m/x"} {
		if ModelAllowed(no) == nil {
			t.Errorf("%q accepted", no)
		}
	}
}

// The Free Models Router is the one OpenRouter identifier the zero-cost guard
// lets through without the suffix (GH #403): the exact one, under its provider.
func TestModelAllowedAcceptsTheFreeRouter(t *testing.T) {
	if err := ModelAllowed(FreeRouter); err != nil {
		t.Fatalf("the free router: %v", err)
	}
	for _, no := range []string{
		"openrouter/OpenRouter/free", // the exact identifier only
		"openrouter/openrouter/free/paid",
		"openrouter/openrouter/free:paid",
		"openrouter/openrouter/freebie",
		"openrouter/x/free",
	} {
		if ModelAllowed(no) == nil {
			t.Errorf("%q accepted", no)
		}
	}
	// The guard stays keyed by the model's own provider.
	for _, other := range []string{"groq/openrouter/free", "groq/x/free"} {
		if err := ModelAllowed(other); err != nil {
			t.Errorf("%s: %v", other, err)
		}
	}
}

// The machine configuration replaces the CLI catalogue: the router is kept
// there as well, a paid OpenRouter model still is not.
func TestCatalogModelsKeepTheRouterFromTheConfiguration(t *testing.T) {
	a := newTestAgent()
	a.Conf = pyjson.O("modeles", []any{FreeRouter, "openrouter/openai/gpt-4o-mini"})
	if l := a.CatalogModels(); len(l) != 1 || l[0].ID != FreeRouter {
		t.Fatalf("configured catalogue = %+v, want the free router alone", l)
	}
}

func TestOpenCodeCommand(t *testing.T) {
	argv, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "-rm everything", Folder: "/r",
		Resumption: "ses_ddb8e0868ffeBclhD2W7x4zASZ", Model: "openrouter/a/b:free", Variant: "high",
		Args: []string{"--model", "openrouter/paid", "--auto", "--pure"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/opencode", "run", "--format", "json", "--print-logs", "--log-level", "ERROR", "--dir", "/r", "--auto", "--session",
		"ses_ddb8e0868ffeBclhD2W7x4zASZ", "--model", "openrouter/a/b:free", "--variant", "high", "--pure",
		"Instruction: -rm everything"}
	if !slices.Equal(argv, want) {
		t.Fatalf("%q", argv)
	}
	if _, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "x", Folder: "/r", Model: "openrouter/a/b"}); err == nil {
		t.Fatal("a paid OpenRouter model went out")
	}
	// Each turn is guarded like the spawn: the router goes out, as `--model` takes it.
	if argv, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "x", Folder: "/r", Model: FreeRouter}); err != nil ||
		!slices.Contains(argv, FreeRouter) {
		t.Fatalf("the free router: %v, %q", err, argv)
	}
	if _, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: strings.Repeat("x", maxPrompt("linux")+1), Folder: "/r"}); err == nil {
		t.Fatal("an oversized prompt went out")
	}
}

const verbose = `openrouter/openai/gpt-4o-mini
{
  "id": "openai/gpt-4o-mini",
  "name": "GPT-4o mini",
  "cost": {"input": 0.15, "output": 0.6},
  "limit": {"context": 128000},
  "capabilities": {"toolcall": true}
}
openrouter/google/gemma-4-31b-it:free
{
  "id": "google/gemma-4-31b-it:free",
  "name": "Gemma 4 31B (free)",
  "cost": {"input": 0, "output": 0, "cache": {"read": 0, "write": 0}},
  "limit": {"context": 262144, "output": 8192},
  "capabilities": {"toolcall": true}
}
openrouter/nvidia/nemotron-3.5-super-vl:free
{
  "id": "nvidia/nemotron-3.5-super-vl:free",
  "name": "Nemotron 3.5 Super VL (free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1000000},
  "capabilities": {"toolcall": true}
}
openrouter/x/no-tools:free
{
  "id": "x/no-tools:free",
  "name": "No tools",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 2000000},
  "capabilities": {"toolcall": false}
}
`

func TestVerboseModels(t *testing.T) {
	l, err := VerboseModels(verbose)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	if l[0].ID != "openrouter/nvidia/nemotron-3.5-super-vl:free" || !l[0].Default || l[0].Window != 1000000 ||
		l[0].Label != "Nemotron 3.5 Super VL (free)" {
		t.Fatalf("%+v", l[0])
	}
	if l[1].ID != "openrouter/google/gemma-4-31b-it:free" || l[1].Default {
		t.Fatalf("%+v", l[1])
	}
}

// The Free Models Router as `opencode models openrouter --verbose` lists it, in
// the shape measured on 1.19.6: cost 0/0, a 200k window, tool calls (GH #403).
const routerVerbose = `openrouter/openrouter/free
{
  "id": "openrouter/free",
  "name": "Free Models Router",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 200000},
  "capabilities": {"toolcall": true}
}
`

func TestVerboseModelsKeepTheFreeRouter(t *testing.T) {
	l, err := VerboseModels(routerVerbose + verbose)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 3 {
		t.Fatalf("%+v", l)
	}
	// By its window, among the `:free` models; the default stays the first.
	if r := l[2]; r.ID != FreeRouter || r.Window != 200000 || r.Label != "Free Models Router" || r.Default {
		t.Fatalf("router = %+v", r)
	}
	if l[0].ID != "openrouter/nvidia/nemotron-3.5-super-vl:free" || l[1].ID != "openrouter/google/gemma-4-31b-it:free" {
		t.Fatalf("the `:free` models moved: %+v", l)
	}
}

// The router is held to what it announces, like a `:free` model: no cost, and
// tool calls.
func TestVerboseModelsHoldTheFreeRouterToZeroCostAndToolCalls(t *testing.T) {
	entry := func(cost, toolCall string) string {
		return "openrouter/openrouter/free\n{\n  \"id\": \"openrouter/free\",\n  \"name\": \"Free Models Router\",\n" + cost +
			"  \"limit\": {\"context\": 200000},\n  \"capabilities\": {\"toolcall\": " + toolCall + "}\n}\n"
	}
	zeroCost := entry("  \"cost\": {\"input\": 0, \"output\": 0},\n", "true")
	for name, out := range map[string]string{
		"paid input":        entry("  \"cost\": {\"input\": 0.1, \"output\": 0},\n", "true"),
		"paid output":       entry("  \"cost\": {\"input\": 0, \"output\": 0.2},\n", "true"),
		"no announced cost": entry("", "true"),
		"no tool call":      entry("  \"cost\": {\"input\": 0, \"output\": 0},\n", "false"),
	} {
		if l, err := VerboseModels(out); err != nil || len(l) != 0 {
			t.Errorf("%s: the router is offered: %+v, err=%v", name, l, err)
		}
	}
	if l, err := VerboseModels(zeroCost); err != nil || len(l) != 1 || l[0].ID != FreeRouter || !l[0].Default || l[0].Window != 200000 {
		t.Fatalf("router = %+v, err=%v, want the one model, the default", l, err)
	}
}

const groqVerbose = `groq/llama-4-scout
{
  "id": "llama-4-scout",
  "name": "Llama 4 Scout",
  "cost": {"input": 0.11, "output": 0.34},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
groq/qwen-qwq-32b
{
  "id": "qwen-qwq-32b",
  "name": "Qwen QwQ 32B",
  "cost": {"input": 0.29, "output": 0.29},
  "limit": {"context": 131072},
  "capabilities": {"toolcall": true}
}
groq/x/no-tools
{
  "id": "x/no-tools",
  "name": "No tools",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 2000000},
  "capabilities": {"toolcall": false}
}
openrouter/nvidia/nemotron-3.5-super-vl:free
{
  "id": "nvidia/nemotron-3.5-super-vl:free",
  "name": "Nemotron 3.5 Super VL (free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1000000},
  "capabilities": {"toolcall": true}
}
`

func TestVerboseModelsForOtherProvider(t *testing.T) {
	l, err := VerboseModelsFor("groq", groqVerbose)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	if l[0].ID != "groq/llama-4-scout" || !l[0].Default || l[0].Window != 1048576 {
		t.Fatalf("%+v", l[0])
	}
	if l[1].ID != "groq/qwen-qwq-32b" || l[1].Default {
		t.Fatalf("%+v", l[1])
	}
	// The zero-cost provider keeps its own rules on the same output.
	if got, err := VerboseModelsFor("openrouter", groqVerbose); err != nil || len(got) != 1 ||
		got[0].ID != "openrouter/nvidia/nemotron-3.5-super-vl:free" {
		t.Fatalf("openrouter over the groq output: %+v, err=%v", got, err)
	}
}

func TestCatalogModelsFollowsWiredProvider(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Candidates = func() []string { return []string{bin} }
	a.readModels = func(bin, provider string) (string, error) {
		if provider == "groq" {
			return groqVerbose, nil
		}
		return verbose, nil
	}
	a.WireAccountProvider("openrouter")
	if got := a.CatalogModels(); len(got) == 0 || !strings.HasPrefix(got[0].ID, "openrouter/") {
		t.Fatalf("openrouter catalogue: %+v", got)
	}
	a.WireAccountProvider("groq")
	if got := a.CatalogModels(); len(got) == 0 || got[0].ID != "groq/llama-4-scout" {
		t.Fatalf("groq catalogue after wiring: %+v", got)
	}
	a.WireAccountProvider("openrouter")
	if got := a.CatalogModels(); len(got) == 0 || !strings.HasPrefix(got[0].ID, "openrouter/") {
		t.Fatalf("openrouter catalogue after rewiring: %+v", got)
	}
}

func TestAddResultAndMidnight(t *testing.T) {
	tk := addSteps(nil, ParseOutput(outputOK), "t1")
	tk = addSteps(tk, ParseOutput(output429), "t2") // no step: unchanged
	if tk.Requests != 1 || tk.Context != 11205 || tk.ContextAt != "t1" {
		t.Fatalf("%+v", tk)
	}
	got := NextUTCMidnight(time.Date(2026, 11, 30, 23, 59, 0, 0, time.UTC))
	if !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
}
