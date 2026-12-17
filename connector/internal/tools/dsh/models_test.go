package dsh

import (
	"os"
	"path/filepath"
	"strings"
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
	patch, err := a.writePatch("dsh-1766000000-1", "openrouter", "openrouter/google/gemma-4-26b-a4b-it:free")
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
	// local goes through the deepseek-official route — and on a local
	// subscription the model's prefix is the endpoint's id, not "local"
	patch, err = a.writePatch("dsh-1766000000-2", "local", "turbine/qwen4-35b-a3b")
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
	// the patch body names the route, never the endpoint's id
	body, err := os.ReadFile(patch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "provider: deepseek-official") ||
		!strings.Contains(string(body), "model: qwen4-35b-a3b") ||
		strings.Contains(string(body), "turbine") {
		t.Fatalf("patch body: %q", body)
	}
	// no model requested: no patch file
	if p, err := a.writePatch("dsh-1766000000-3", "local", ""); err != nil || p != "" {
		t.Fatalf("empty model: patch %q err %v", p, err)
	}
	// a paid model is refused at the patch
	if _, err := a.writePatch("dsh-1766000000-4", "openrouter", "openrouter/paid-model"); err == nil {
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
	env := []string{"OPENROUTER_API_KEY=set", "PATH=/usr/bin"}
	if !a.dshReadable("openrouter", env) {
		t.Fatal("openrouter readable via its env var in the turn environment")
	}
	if a.dshReadable("anthropic", env) {
		t.Fatal("anthropic not readable without its env var")
	}
	localEnv := []string{"DEEPSEEK_BASE_URL=http://local-endpoint/v1", "DEEPSEEK_API_KEY=set"}
	if !a.dshReadable("local", localEnv) {
		t.Fatal("local readable via DEEPSEEK_BASE_URL (the local endpoint's address)")
	}
	// judged on the turn environment, not the connector's own: without the
	// base URL, local is NOT readable (it would reach the paid API)
	if a.dshReadable("local", []string{"DEEPSEEK_API_KEY=set"}) {
		t.Fatal("local without DEEPSEEK_BASE_URL is NOT readable (it would reach the paid API)")
	}
}

func TestRouteEnv(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	env := []string{"DEEPSEEK_BASE_URL=http://local-endpoint/v1", "DEEPSEEK_API_KEY=set", "PATH=/usr/bin"}
	// local: base URL present, env kept
	out, err := a.routeEnv(env, "local")
	if err != nil || len(out) != len(env) {
		t.Fatalf("local with base URL: out=%v err=%v", out, err)
	}
	// local: no base URL → refusal with the reason (never the paid API)
	if _, err := a.routeEnv([]string{"DEEPSEEK_API_KEY=set"}, "local"); err == nil {
		t.Fatal("local without DEEPSEEK_BASE_URL must be refused")
	}
	// another named account: the local address is stripped
	out, err = a.routeEnv(env, "deepseek-official")
	if err != nil {
		t.Fatal(err)
	}
	if envValue(out, "DEEPSEEK_BASE_URL") != "" || len(out) != len(env)-1 {
		t.Fatalf("deepseek-official must not inherit the local address: %v", out)
	}
	// no account named: the tool's own environment is left alone
	out, err = a.routeEnv(env, "")
	if err != nil || len(out) != len(env) {
		t.Fatalf("no provider: env unchanged: %v %v", out, err)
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
