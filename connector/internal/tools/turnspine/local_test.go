package turnspine

import "testing"

// The local subscription, with the exact parameters of a real launch: the
// server sends provider "local" and model "<endpoint-id>/<model>" — the
// prefix is the endpoint's id, never a provider name to compare with
// "local".
func TestLocalSubscriptionRule(t *testing.T) {
	t.Parallel()
	const provider = "local"
	const model = "turbine/qwen4-35b-a3b"
	if !IsLocal(provider) || IsLocal("openrouter") || IsLocal("") {
		t.Fatal("IsLocal")
	}
	if got := ModelPrefix(model); got != "turbine" {
		t.Fatalf("ModelPrefix(%q) = %q, want the endpoint's id", model, got)
	}
	// a local subscription serves the model whatever its prefix
	if !ServesModel(provider, model) {
		t.Fatal("a local subscription serves its endpoint's models")
	}
	// another provider serves only its own prefix
	if ServesModel("openrouter", model) {
		t.Fatal("openrouter must not serve the local endpoint's model")
	}
	if !ServesModel("openrouter", "openrouter/google/gemma-4-26b-a4b-it:free") {
		t.Fatal("openrouter serves its own models")
	}
	// the Odea provider stays "local" whatever the model's prefix
	if got := OdeaProvider(provider, model); got != LocalProvider {
		t.Fatalf("OdeaProvider(%q, %q) = %q, want %q", provider, model, got, LocalProvider)
	}
	// another subscription: the model's prefix names the provider
	if got := OdeaProvider("openrouter", "openrouter/google/gemma-4-26b-a4b-it:free"); got != "openrouter" {
		t.Fatalf("OdeaProvider = %q, want openrouter", got)
	}
	if got := OdeaProvider("", model); got != "turbine" {
		t.Fatalf("no subscription named: the prefix is all we have: %q", got)
	}
}
