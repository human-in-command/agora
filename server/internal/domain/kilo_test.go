package domain

import (
	"testing"
)

// Kilo Gateway, served by OpenCode under the "kilo" provider, is a free-tier
// account only: the server offers only its `:free` identifiers (or its free
// auto-router), at the levels the shipped grid ranks them, and a free-tier
// account is never treated as ZDR.

func TestOfferModelAllowedKiloFreeOnly(t *testing.T) {
	for _, ok := range [][2]string{
		{"kilo", "kilo/z-ai/glm-5.3:free"},
		{"kilo", "kilo/nvidia/nemotron-3-ultra-550b-a55b:free"},
		{"kilo", "kilo/nvidia/nemotron-3.5-super-vl:free"},
		{"kilo", KiloFreeRouter},
		{"Kilo", " KILO/Z-AI/GLM-5.3:FREE "},
	} {
		if !OfferModelAllowed(ok[0], ok[1]) {
			t.Errorf("%s/%s refused", ok[0], ok[1])
		}
	}
	for _, no := range [][2]string{
		{"kilo", "kilo/z-ai/glm-5.3"},
		{"kilo", "kilo/openai/gpt-5"},
		{"kilo", "kilo/kilo-auto/frontier"},
		// Zero announced cost in the measured catalog, but not a `:free`
		// identifier: never offered.
		{"kilo", "kilo/meta/muse-ember-1.1"},
		{"kilo", "glm-5.3:free"}, // no provider path: what a machine declares completes it
		{"kilo", "free"},
		{"kilo", "kilo/"},
		{"kilo", ""},
		{"openrouter", KiloFreeRouter}, // each router stays with its own provider
	} {
		if OfferModelAllowed(no[0], no[1]) {
			t.Errorf("%s/%q accepted", no[0], no[1])
		}
	}
}

var kiloDeclaredModels = []string{
	"kilo/z-ai/glm-5.3:free",
	"kilo/nvidia/nemotron-3-ultra-550b-a55b:free",
	"kilo/meta/muse-ember-1.1:free",
	"kilo/nvidia/nemotron-3.5-super-vl:free",
	"kilo/recursive/flint-v1.1:free",
	KiloFreeRouter,
}

func kiloGridLines(t *testing.T) map[string]AvailableModel {
	t.Helper()
	out := map[string]AvailableModel{}
	for _, m := range ModelsFor([]Installation{declaring("opencode", kiloDeclaredModels...)}) {
		if m.Tool == "opencode" && m.Account == "kilo" {
			out[m.ID] = m
		}
	}
	return out
}

// The shipped Kilo grid names the free router alone, basic to standard: the gateway adds
// and withdraws free models within days, and still lists some it no longer serves. The free
// models stay launchable when named, like any unranked model.
func TestKiloGridRanksTheFreeRouterAlone(t *testing.T) {
	lines := kiloGridLines(t)
	m, ok := lines["free"]
	if !ok || len(lines) != 1 {
		t.Fatalf("kilo grid lines = %+v, want the router alone", lines)
	}
	if m.Rank != BasicRank || !m.ServesRank(BasicRank) || !m.ServesRank(StandardRank) || m.ServesRank(AdvancedRank) {
		t.Errorf("the router must serve basic and standard only: %+v", m)
	}
}

func TestKiloSessionLevels(t *testing.T) {
	for id, want := range map[string]string{
		"kilo/z-ai/glm-5.3:free":                      "standard", // named: the level GLM-5.3 has elsewhere
		"kilo/nvidia/nemotron-3-ultra-550b-a55b:free": "",
		KiloFreeRouter:                                "basic",
	} {
		if got := ResolveSessionLevel("opencode", id, "", nil, nil); got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	// An unranked paid Kilo model has no level under OpenCode: naming it is
	// the caller's explicit choice, never an automatic pick's.
	if got := ResolveSessionLevel("opencode", "kilo/openai/gpt-5", "", nil, nil); got != "" {
		t.Errorf("paid kilo model level = %q, want none", got)
	}
	// No spillover onto other tools or providers: a ZCode GLM the grid
	// retires, and a retired Zen model of the VL family, stay unranked.
	if got := ResolveSessionLevel("zcode", "account:some-plan/GLM-5.4", "", nil, nil); got != "" {
		t.Errorf("zcode GLM-5.4 level = %q, want none", got)
	}
	if got := ResolveSessionLevel("opencode", "opencode/nemotron-3.5-super-vl-free", "", nil, nil); got != "" {
		t.Errorf("retired zen VL model level = %q, want none", got)
	}
}

// A free-tier account is never treated as ZDR, however the owner marks it:
// Kilo (and any free gateway) stays out of a project that requires zero data
// retention, by its models and by its tool.
func TestKiloFreeAccountNeverZDR(t *testing.T) {
	accounts := []ToolAccount{
		{ID: 7, Provider: "kilo", BillingTier: BillingTierFree, ZDR: ZDRMarkYes},
		{ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes},
		{ID: 9, Provider: "openrouter", BillingTier: BillingTierFree, ZDR: ZDRMarkYes},
	}
	if providerZDR("kilo", accounts) {
		t.Fatal("a free Kilo account marked ZDR must never count as ZDR")
	}
	if providerZDR("openrouter", accounts) {
		t.Fatal("a free OpenRouter account marked ZDR must never count as ZDR either")
	}
	if !providerZDR("anthropic", accounts) {
		t.Fatal("control: the paid ZDR-marked account stays ZDR")
	}
	if allowed := ZDRAllowedProviders(accounts); allowed["kilo"] || allowed["openrouter"] || !allowed["anthropic"] {
		t.Fatalf("ZDR allowed providers = %+v, want anthropic alone", allowed)
	}

	const repos = `"repositories":[{"name":"private-app","path":"/home/dev/private-app"}]`
	insts := []Installation{
		{ID: 1, MachineID: 10, Tool: "opencode", Capabilities: []byte(`{"models":["` + KiloFreeRouter + `","` + kiloDeclaredModels[1] + `"],` + repos + `}`)},
		{ID: 2, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{` + repos + `}`)},
	}
	kiloOffered := func(usable []Installation, p ProjectMarks) []AvailableModel {
		var out []AvailableModel
		for _, m := range ModelsOffered(ModelsFor(usable), usable, accounts, p, true) {
			if m.Account == "kilo" {
				out = append(out, m)
			}
		}
		return out
	}
	got := kiloOffered(insts, ProjectMarks{})
	if len(got) == 0 {
		t.Fatal("without the requirement the Kilo models are offered")
	}
	basic := false
	for _, m := range got {
		if m.Rank > BasicRank {
			t.Errorf("offered kilo model %+v ranks above basic", m)
		}
		if (m.ID == KiloFreeRouter || m.ID == "free") && m.Rank == BasicRank {
			basic = true
		}
	}
	if !basic {
		t.Fatalf("the Kilo router is not offered at basic: %+v", got)
	}
	client := ProjectMarks{Name: "Client site", ClientZDR: true}
	usable := InstallationsForProject(insts, accounts, client)
	if got := kiloOffered(usable, client); len(got) != 0 {
		t.Fatalf("a client ZDR project is offered Kilo models: %+v", got)
	}
	if ref := CheckProjectModel(client, "opencode", kiloDeclaredModels[0], insts, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectModel(Kilo GLM) = %+v, want 409 client_zdr_required", ref)
	}
}

func TestResolveUsageSessionProviderKilo(t *testing.T) {
	if got := ResolveUsageSessionProvider("", "kilo/z-ai/glm-5.3:free", "opencode", "opencode"); got != "kilo" {
		t.Fatalf("unbound kilo model resolved to %q, want kilo", got)
	}
	if got := ResolveUsageSessionProvider("openrouter", "kilo/z-ai/glm-5.3:free", "opencode", "opencode"); got != "openrouter" {
		t.Fatalf("a bound account provider must win, got %q", got)
	}
}
