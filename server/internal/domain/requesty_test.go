package domain

import (
	"testing"
)

// Requesty, served by OpenCode under the "requesty" provider, is a free-tier
// account only: the server offers only the zero-cost models of its
// whitelist, at basic only, a concurrent-requests refusal is a retry_at
// wait rather than a failure, and a free-tier account is never treated as
// ZDR.

func TestOfferModelAllowedRequestyWhitelistOnly(t *testing.T) {
	for _, ok := range [][2]string{
		{"requesty", "requesty/google/gemma-4-31b-it"},
		{"requesty", "requesty/nvidia/nemotron-3-ultra-550b-a55b"},
		{"requesty", "requesty/nvidia/nemotron-3.5-lightning-30b-a3b"},
		{"requesty", "requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning"},
		{"Requesty", " REQUESTY/NVIDIA/NEMOTRON-3-ULTRA-550B-A55B "},
	} {
		if !OfferModelAllowed(ok[0], ok[1]) {
			t.Errorf("%s/%s refused", ok[0], ok[1])
		}
	}
	for _, no := range [][2]string{
		{"requesty", "requesty/openai/gpt-5"},
		{"requesty", "requesty/google/gemma-4-31b-it:free"}, // no `:free` form is whitelisted
		{"requesty", "requesty/nvidia/nemotron-3-ultra-550b-a55b:free"},
		{"requesty", "requesty/meta/muse-ember-1.1:free"},
		{"requesty", "gemma-4-31b-it"}, // no provider path: what a machine declares completes it
		{"requesty", "requesty/"},
		{"requesty", ""},
		{"kilo", "requesty/nvidia/nemotron-3-ultra-550b-a55b"}, // each whitelist stays with its provider
		{"openrouter", "requesty/google/gemma-4-31b-it"},
	} {
		if OfferModelAllowed(no[0], no[1]) {
			t.Errorf("%s/%q accepted", no[0], no[1])
		}
	}
}

var requestyDeclaredModels = []string{
	"requesty/google/gemma-4-31b-it",
	"requesty/nvidia/nemotron-3-ultra-550b-a55b",
	"requesty/nvidia/nemotron-3.5-lightning-30b-a3b",
	"requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning",
}

func requestyGridLines(t *testing.T, insts []Installation) map[string]AvailableModel {
	t.Helper()
	out := map[string]AvailableModel{}
	for _, m := range ModelsFor(insts) {
		if m.Tool == "opencode" && m.Account == "requesty" {
			out[m.ID] = m
		}
	}
	return out
}

// The shipped Requesty grid: the four whitelisted models, named outright
// (exact lines, like Kilo's GLM), every one at basic only. Named-outright
// lines ship without any declaration, as bare names; OfferModelAllowed
// holds them out of automatic selection until a machine declares them.
func TestRequestyGridRanksItsWhitelistedModels(t *testing.T) {
	wantIDs := map[string]bool{
		"gemma-4-31b-it":                         true,
		"nemotron-3-ultra-550b-a55b":             true,
		"nemotron-3.5-lightning-30b-a3b":         true,
		"nemotron-3-nano-omni-30b-a3b-reasoning": true,
	}
	for _, tc := range []struct {
		name  string
		insts []Installation
	}{
		{"declared", []Installation{declaring("opencode", requestyDeclaredModels...)}},
		{"undeclared", nil},
	} {
		lines := requestyGridLines(t, tc.insts)
		if len(lines) != len(wantIDs) {
			t.Fatalf("%s: requesty grid lines = %+v, want %d bare names", tc.name, lines, len(wantIDs))
		}
		for id := range wantIDs {
			m, ok := lines[id]
			if !ok {
				t.Errorf("%s: no requesty line for %q in %+v", tc.name, id, lines)
				continue
			}
			if m.Rank != BasicRank {
				t.Errorf("%s: %s rank = %d, want basic", tc.name, id, m.Rank)
			}
			if !m.ServesRank(BasicRank) || m.ServesRank(StandardRank) || m.ServesRank(AdvancedRank) {
				t.Errorf("%s: %s must serve basic only: %+v", tc.name, id, m)
			}
			if m.UpToRank != 0 {
				t.Errorf("%s: %s up_to = %d, want none (basic only)", tc.name, id, m.UpToRank)
			}
		}
	}
}

func TestRequestySessionLevels(t *testing.T) {
	for _, id := range requestyDeclaredModels {
		if got := ResolveSessionLevel("opencode", id, "", nil); got != "basic" {
			t.Errorf("%s = %q, want basic", id, got)
		}
	}
	// A non-whitelisted Requesty model has no level under OpenCode: naming
	// it is the caller's explicit choice, never an automatic pick's — and
	// the connector refuses it outright.
	if got := ResolveSessionLevel("opencode", "requesty/openai/gpt-5", "", nil); got != "" {
		t.Errorf("non-whitelisted requesty model level = %q, want none", got)
	}
	// No spillover onto a Kilo model of the same family: its own grid ranks
	// it, at basic like every Kilo free model now.
	if got := ResolveSessionLevel("opencode", "kilo/nvidia/nemotron-3-ultra-550b-a55b:free", "", nil); got != "basic" {
		t.Errorf("kilo ultra level = %q, want basic", got)
	}
}

// A free-tier account is never treated as ZDR, however the owner marks it:
// Requesty stays out of a project that requires zero data retention.
func TestRequestyFreeAccountNeverZDR(t *testing.T) {
	accounts := []ToolAccount{
		{ID: 7, Provider: "requesty", BillingTier: BillingTierFree, ZDR: ZDRMarkYes},
		{ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes},
	}
	if providerZDR("requesty", accounts) {
		t.Fatal("a free Requesty account marked ZDR must never count as ZDR")
	}
	if !providerZDR("anthropic", accounts) {
		t.Fatal("control: the paid ZDR-marked account stays ZDR")
	}
	if allowed := ZDRAllowedProviders(accounts); allowed["requesty"] || !allowed["anthropic"] {
		t.Fatalf("ZDR allowed providers = %+v, want anthropic alone", allowed)
	}

	const repos = `"repositories":[{"name":"private-app","path":"/home/dev/private-app"}]`
	insts := []Installation{
		{ID: 1, MachineID: 10, Tool: "opencode", Capabilities: []byte(`{"models":["` + requestyDeclaredModels[0] + `","` + requestyDeclaredModels[1] + `"],` + repos + `}`)},
		{ID: 2, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{` + repos + `}`)},
	}
	requestyOffered := func(usable []Installation, p ProjectMarks) []AvailableModel {
		var out []AvailableModel
		for _, m := range ModelsOffered(ModelsFor(usable), usable, accounts, p, true) {
			if m.Account == "requesty" {
				out = append(out, m)
			}
		}
		return out
	}
	got := requestyOffered(insts, ProjectMarks{})
	if len(got) == 0 {
		t.Fatal("without the requirement the Requesty models are offered")
	}
	for _, m := range got {
		if m.Rank != BasicRank {
			t.Errorf("offered requesty model %+v must rank basic only", m)
		}
	}
	client := ProjectMarks{Name: "Client site", ClientZDR: true}
	usable := InstallationsForProject(insts, accounts, client)
	if got := requestyOffered(usable, client); len(got) != 0 {
		t.Fatalf("a client ZDR project is offered Requesty models: %+v", got)
	}
	if ref := CheckProjectModel(client, "opencode", requestyDeclaredModels[0], insts, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectModel(Requesty Gemma) = %+v, want 409 client_zdr_required", ref)
	}
}

func TestRequestyConcurrentLimitIsAWait(t *testing.T) {
	if !IsFreeFailureTriggeringBackoff("limit of concurrent requests") {
		t.Fatal("a concurrent-requests refusal must place a free account in retry_at backoff")
	}
}

func TestResolveUsageSessionProviderRequesty(t *testing.T) {
	if got := ResolveUsageSessionProvider("", "requesty/google/gemma-4-31b-it", "opencode", "opencode"); got != "requesty" {
		t.Fatalf("unbound requesty model resolved to %q, want requesty", got)
	}
	if got := ResolveUsageSessionProvider("kilo", "requesty/google/gemma-4-31b-it", "opencode", "opencode"); got != "kilo" {
		t.Fatalf("a bound account provider must win, got %q", got)
	}
}
