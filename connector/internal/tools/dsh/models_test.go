package dsh

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModelAllowed(t *testing.T) {
	t.Parallel()
	if err := ModelAllowed("openrouter/google/gemma-4-26b-a4b-it:free"); err != nil {
		t.Fatalf("free OpenRouter model must be allowed: %v", err)
	}
	if err := ModelAllowed("openrouter/paid-model"); err == nil {
		t.Fatal("paid OpenRouter model on a free account must be refused")
	}
	if err := ModelAllowed("local/qwen4-35b-a3b"); err != nil {
		t.Fatalf("local model must be allowed (any provider but the free-tier routers is unrestricted): %v", err)
	}
	if err := ModelAllowed("no-slash"); err == nil {
		t.Fatal("expected refusal for a model without provider")
	}
}

func TestRouteFor(t *testing.T) {
	t.Parallel()
	if got := routeFor("local"); got != "deepseek-official" {
		t.Fatalf("local → %q, want deepseek-official", got)
	}
	if got := routeFor("OpenRouter"); got != "openrouter" {
		t.Fatalf("openrouter → %q", got)
	}
}

func TestWritePatchAndModelPatch(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	a, _ := newTestAgent(t)
	a.patchesDir = filepath.Join(d, "patches")
	patch, err := a.writePatch("dsh-1766000000-1", "openrouter/google/gemma-4-26b-a4b-it:free")
	if err != nil {
		t.Fatal(err)
	}
	got, err := modelPatch(patch)
	if err != nil {
		t.Fatal(err)
	}
	if got != "openrouter/google/gemma-4-26b-a4b-it:free" {
		t.Fatalf("modelPatch = %q", got)
	}
	// local goes through the deepseek-official route
	patch, err = a.writePatch("dsh-1766000000-2", "local/qwen4-35b-a3b")
	if err != nil {
		t.Fatal(err)
	}
	got, err = modelPatch(patch)
	if err != nil {
		t.Fatal(err)
	}
	if got != "deepseek-official/qwen4-35b-a3b" {
		t.Fatalf("local patch = %q, want deepseek-official/qwen4-35b-a3b", got)
	}
	// no model requested: no patch file
	if p, err := a.writePatch("dsh-1766000000-3", ""); err != nil || p != "" {
		t.Fatalf("empty model: patch %q err %v", p, err)
	}
	// a paid model is refused at the patch
	if _, err := a.writePatch("dsh-1766000000-4", "openrouter/paid-model"); err == nil {
		t.Fatal("expected refusal for a paid model on a free account")
	}
	// the patch file must exist for modelPatch
	if _, err := modelPatch(filepath.Join(d, "nope.yml")); err == nil {
		t.Fatal("expected error for a missing patch file")
	}
	_ = os.Remove(patch)
}

func TestDshReadable(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	a.getenv = func(k string) string {
		if k == "OPENROUTER_API_KEY" {
			return "set"
		}
		return ""
	}
	if !a.dshReadable("openrouter") {
		t.Fatal("openrouter readable via its env var")
	}
	if a.dshReadable("anthropic") {
		t.Fatal("anthropic not readable without its env var")
	}
	a.getenv = func(k string) string {
		if k == "DEEPSEEK_BASE_URL" {
			return "http://local-endpoint/v1"
		}
		return ""
	}
	if !a.dshReadable("local") {
		t.Fatal("local readable via DEEPSEEK_BASE_URL (the route's base URL)")
	}
}

func TestCatalogModelsForConfOnly(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	// no conf models: empty catalog (the server levels files pick the model,
	// the launch re-checks it)
	if got := a.CatalogModelsFor("openrouter"); len(got) != 0 {
		t.Fatalf("conf-less catalog must be empty, got %v", got)
	}
}
