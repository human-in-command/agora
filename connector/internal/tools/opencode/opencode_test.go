package opencode

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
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
	up := ParseOutput(output429)
	if up.Err() == nil || !up.RateLimited() || up.DailyQuotaSpent() || up.Session == "" {
		t.Fatalf("upstream: %+v", up)
	}
	day := ParseOutput(outputDaily)
	if !day.RateLimited() || !day.DailyQuotaSpent() {
		t.Fatalf("daily: %+v", day)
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

func TestOpenCodeCommand(t *testing.T) {
	argv, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "-rm everything", Folder: "/r",
		Resumption: "ses_ddb8e0868ffeBclhD2W7x4zASZ", Model: "openrouter/a/b:free", Variant: "high",
		Args: []string{"--model", "openrouter/paid", "--auto", "--pure"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/opencode", "run", "--format", "json", "--dir", "/r", "--auto", "--session",
		"ses_ddb8e0868ffeBclhD2W7x4zASZ", "--model", "openrouter/a/b:free", "--variant", "high", "--pure",
		"Instruction: -rm everything"}
	if !slices.Equal(argv, want) {
		t.Fatalf("%q", argv)
	}
	if _, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "x", Folder: "/r", Model: "openrouter/a/b"}); err == nil {
		t.Fatal("a paid OpenRouter model went out")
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
	l := VerboseModels(verbose)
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
	l := VerboseModelsFor("groq", groqVerbose)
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
	if got := VerboseModelsFor("openrouter", groqVerbose); len(got) != 1 ||
		got[0].ID != "openrouter/nvidia/nemotron-3.5-super-vl:free" {
		t.Fatalf("openrouter over the groq output: %+v", got)
	}
}

func TestCatalogModelsFollowsWiredProvider(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	a := &Agent{
		conf:       pyjson.New(),
		candidates: func() []string { return []string{bin} },
		readModels: func(bin, provider string) (string, error) {
			if provider == "groq" {
				return groqVerbose, nil
			}
			return verbose, nil
		},
	}
	if got := a.CatalogModels(); len(got) == 0 || !strings.HasPrefix(got[0].ID, "openrouter/") {
		t.Fatalf("default provider catalogue: %+v", got)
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
	tk := addResult(nil, ParseOutput(outputOK), "t1")
	tk = addResult(tk, ParseOutput(output429), "t2") // no step: unchanged
	if tk.Turns != 1 || tk.Context != 11205 || tk.ContextAt != "t1" {
		t.Fatalf("%+v", tk)
	}
	got := NextUTCMidnight(time.Date(2026, 11, 30, 23, 59, 0, 0, time.UTC))
	if !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
}
