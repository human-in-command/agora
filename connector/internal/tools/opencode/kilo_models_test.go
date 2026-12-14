package opencode

import (
	"strings"
	"testing"
)

// Kilo Gateway is a free-tier account only: a `kilo/…` identifier must be a
// `:free` variant or the Kilo free auto-router, at spawn and in the catalog,
// whatever a paid model's name or announced cost says.
func TestModelAllowedKiloFreeOnly(t *testing.T) {
	for _, ok := range []string{
		"kilo/z-ai/glm-5.3:free",
		"kilo/nvidia/nemotron-3-ultra-550b-a55b:free",
		"kilo/nvidia/nemotron-3.5-super-vl:free",
		KiloFreeRouter,
		// The other providers' rules are unchanged.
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
		"kilo/z-ai/glm-5.3",
		"kilo/nvidia/nemotron-3-ultra-550b-a55b",
		"kilo/openai/gpt-5",
		"kilo/kilo-auto/frontier",
		"kilo/kilo-auto/balanced",
		// Zero announced cost in the measured catalog, but no `:free`
		// identifier: the free rule holds the name, not the price alone.
		"kilo/meta/muse-ember-1.1",
		"kilo/recursive/flint-v1.1",
		"kilo/~z-ai/glm-latest:free",
	} {
		if err := ModelAllowed(no); err == nil {
			t.Errorf("ModelAllowed(%q) = nil, want refusal", no)
		}
	}
}

// The Kilo catalog as `opencode models kilo --verbose` measures it: paid
// models at a nonzero cost, `:free` variants at zero cost, and anomalies on
// both sides (a `:free` name at a paid cost, a zero-cost name without
// `:free`). Only zero-cost `:free` variants and the free router, able to
// call tools, are offered.
const kiloVerbose = `kilo/z-ai/glm-5.3
{
  "id": "z-ai/glm-5.3",
  "name": "GLM 5.3",
  "cost": {"input": 1.4, "output": 4.4},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
kilo/z-ai/glm-5.3:free
{
  "id": "z-ai/glm-5.3:free",
  "name": "GLM 5.3 (Kilo Free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
kilo/z-ai/glm-latest:free
{
  "id": "z-ai/glm-latest:free",
  "name": "GLM Latest (paid under a free name)",
  "cost": {"input": 1.4, "output": 4.4},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
kilo/meta/muse-ember-1.1
{
  "id": "meta/muse-ember-1.1",
  "name": "Muse Ember 1.1",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1048576},
  "capabilities": {"toolcall": true}
}
kilo/nvidia/nemotron-3-ultra-550b-a55b:free
{
  "id": "nvidia/nemotron-3-ultra-550b-a55b:free",
  "name": "Nemotron 3 Ultra 550B (Kilo Free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1000000},
  "capabilities": {"toolcall": true}
}
kilo/nvidia/nemotron-3.5-super-vl:free
{
  "id": "nvidia/nemotron-3.5-super-vl:free",
  "name": "Nemotron 3.5 Super VL (Kilo Free)",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 1000000},
  "capabilities": {"toolcall": false}
}
kilo/kilo-auto/free
{
  "id": "kilo-auto/free",
  "name": "Kilo Auto Free",
  "cost": {"input": 0, "output": 0},
  "limit": {"context": 256000},
  "capabilities": {"toolcall": true}
}
kilo/kilo-auto/frontier
{
  "id": "kilo-auto/frontier",
  "name": "Kilo Auto Frontier",
  "cost": {"input": 5, "output": 25},
  "limit": {"context": 1000000},
  "capabilities": {"toolcall": true}
}
`

func TestVerboseModelsForKiloFreeOnly(t *testing.T) {
	l, err := VerboseModelsFor(KiloProvider, kiloVerbose)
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
	want := "kilo/z-ai/glm-5.3:free,kilo/nvidia/nemotron-3-ultra-550b-a55b:free,kilo/kilo-auto/free"
	if got := strings.Join(ids, ","); got != want {
		t.Fatalf("kilo catalog = %s, want %s", got, want)
	}
	if !l[0].Default {
		t.Fatalf("the GLM free model must be the default: %+v", l[0])
	}
	if l[1].Default || l[2].Default {
		t.Fatalf("only the first model is the default: %+v", l)
	}
	// No paid Kilo model slips in through another provider's reading either:
	// the same listing under the OpenRouter provider offers nothing.
	if l, err := VerboseModelsFor(FreeProvider, kiloVerbose); err != nil || len(l) != 0 {
		t.Fatalf("openrouter reading of the kilo listing = (%+v, %v), want none", l, err)
	}
}
