package opencode

import (
	"strings"
	"testing"
)

// Requesty is a free-tier account only: a `requesty/…` identifier must be on
// the zero-cost whitelist, at spawn and in the catalog, whatever a model's
// name or announced cost says. A `:free` form is not whitelisted.
func TestModelAllowedRequestyWhitelistOnly(t *testing.T) {
	for _, ok := range []string{
		"requesty/google/gemma-4-31b-it",
		"requesty/nvidia/nemotron-3-ultra-550b-a55b",
		"requesty/nvidia/nemotron-3.5-lightning-30b-a3b",
		"requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning",
		// The other providers' rules are unchanged.
		"kilo/z-ai/glm-5.3:free",
		KiloFreeRouter,
		"openrouter/google/gemma-4-31b-it:free",
		FreeRouter,
		"groq/llama-3.3-70b-versatile",
		"opencode/big-pickle",
	} {
		if err := ModelAllowed(ok); err != nil {
			t.Errorf("ModelAllowed(%q) = %v, want nil", ok, err)
		}
	}
	for _, no := range []string{
		"requesty/openai/gpt-5",
		"requesty/nvidia/nemotron-3-ultra-550b-a55b:free",
		"requesty/google/gemma-4-31b-it:free",
		"requesty/meta/muse-ember-1.1:free",
		"requesty/meta/muse-ember-1.1",
		"requesty/nvidia/nemotron-3.5-super-vl:free",
	} {
		if err := ModelAllowed(no); err == nil {
			t.Errorf("ModelAllowed(%q) = nil, want refusal", no)
		}
	}
}

// The Requesty catalog as `opencode models requesty --verbose` measures it:
// whitelisted models at zero cost, anomalies on both sides (a whitelisted
// name at a paid cost, a non-whitelisted name at zero cost, a `:free` form
// of a whitelisted model). Only zero-cost whitelisted models able to call
// tools are offered.
const requestyVerbose = `requesty/google/gemma-4-31b-it
{
  "id": "google/gemma-4-31b-it",
  "name": "Gemma 4 31B (Requesty Free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 262144},
  "capabilities": {"toolcall": true}
}
requesty/nvidia/nemotron-3-ultra-550b-a55b
{
  "id": "nvidia/nemotron-3-ultra-550b-a55b",
  "name": "Nemotron 3 Ultra 550B (Requesty Free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
requesty/nvidia/nemotron-3-ultra-550b-a55b:free
{
  "id": "nvidia/nemotron-3-ultra-550b-a55b:free",
  "name": "Nemotron 3 Ultra (free form, not whitelisted)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
requesty/nvidia/nemotron-3.5-lightning-30b-a3b
{
  "id": "nvidia/nemotron-3.5-lightning-30b-a3b",
  "name": "Nemotron 3.5 Lightning 30B (Requesty Free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1000000},
  "capabilities": {"toolcall": true}
}
requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning
{
  "id": "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning",
  "name": "Nemotron 3 Nano Omni (paid under a whitelisted name)",
  "cost": {"input": 1, "output": 2},
  "limit": {"context": 131072},
  "capabilities": {"toolcall": true}
}
requesty/openai/gpt-5
{
  "id": "openai/gpt-5",
  "name": "GPT-5 (zero cost, not whitelisted)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 400000},
  "capabilities": {"toolcall": true}
}
`

func TestVerboseModelsForRequestyWhitelistOnly(t *testing.T) {
	l, err := VerboseModelsFor(RequestyProvider, requestyVerbose)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range l {
		ids = append(ids, m.ID)
		if m.Window <= 0 {
			t.Errorf("model %s has no window", m.ID)
		}
	}
	want := "requesty/nvidia/nemotron-3-ultra-550b-a55b,requesty/nvidia/nemotron-3.5-lightning-30b-a3b,requesty/google/gemma-4-31b-it"
	if got := strings.Join(ids, ","); got != want {
		t.Fatalf("requesty catalog = %s, want %s", got, want)
	}
	if !l[0].Default {
		t.Fatalf("the largest-window whitelisted model must be the default: %+v", l[0])
	}
	if l[1].Default || l[2].Default {
		t.Fatalf("only the first model is the default: %+v", l)
	}
	// No whitelisted Requesty model slips in through another provider's
	// reading either: the same listing under Kilo or OpenRouter offers
	// nothing.
	for _, provider := range []string{KiloProvider, FreeProvider} {
		if l, err := VerboseModelsFor(provider, requestyVerbose); err != nil || len(l) != 0 {
			t.Fatalf("%s reading of the requesty listing = (%+v, %v), want none", provider, l, err)
		}
	}
}
