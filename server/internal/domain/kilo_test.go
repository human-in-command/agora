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

// The shipped Kilo grid: GLM 5.3 and Nemotron 3 Ultra at standard, the rest
// of the ranked free catalog at basic up to standard — never higher. The
// GLM line is exact (not a `{version}` family line): a generic GLM family
// line would also rank other tools' GLM models in the cross-tool fallback.
// The Nemotron VL free model carries no line: ranking its family would also
// rank a retired OpenCode Zen model of the same family. It stays launchable
// when named, like any unranked model.
func TestKiloGridRanksItsFreeModels(t *testing.T) {
	lines := kiloGridLines(t)
	if len(lines) != 5 {
		t.Fatalf("kilo grid lines = %+v, want 5", lines)
	}
	for id, wantRank := range map[string]int{
		"glm-5.3": StandardRank, // completed to kilo/z-ai/glm-5.3:free by the machine declaration
		"kilo/nvidia/nemotron-3-ultra-550b-a55b:free": StandardRank,
		"kilo/meta/muse-ember-1.1:free":               BasicRank,
		"kilo/recursive/flint-v1.1:free":              BasicRank,
		"free":                                        BasicRank, // the router, as the grid names it
	} {
		m, ok := lines[id]
		if !ok {
			t.Errorf("no kilo line for %q in %+v", id, lines)
			continue
		}
		if m.Rank != wantRank {
			t.Errorf("%s rank = %d, want %d", id, m.Rank, wantRank)
		}
	}
	for _, id := range []string{
		"kilo/meta/muse-ember-1.1:free",
		"kilo/recursive/flint-v1.1:free",
		"free",
	} {
		m := lines[id]
		if !m.ServesRank(BasicRank) || !m.ServesRank(StandardRank) || m.ServesRank(AdvancedRank) {
			t.Errorf("%s must serve basic and standard only: %+v", id, m)
		}
		if m.UpToRank != StandardRank {
			t.Errorf("%s up_to = %d, want standard", id, m.UpToRank)
		}
	}
	for _, id := range []string{"glm-5.3", "kilo/nvidia/nemotron-3-ultra-550b-a55b:free"} {
		m := lines[id]
		if !m.ServesRank(StandardRank) || m.ServesRank(AdvancedRank) {
			t.Errorf("%s must serve standard but not advanced: %+v", id, m)
		}
	}
	// A machine that declares no Kilo model gets no Kilo versioned line: only
	// the two bare names the grid gives outright, held out by resolution.
	if got := kiloGridLinesAt(t, nil); len(got) != 2 {
		t.Fatalf("kilo lines without any declaration = %+v, want glm-5.3 and free alone", got)
	}
	// The unranked VL model and other tools' GLM models stay out of the Kilo
	// lines: exact GLM, and no family line for the VL family.
	if _, ok := lines["kilo/nvidia/nemotron-3.5-super-vl:free"]; ok {
		t.Error("the VL free model must carry no Kilo grid line")
	}
}

func kiloGridLinesAt(t *testing.T, insts []Installation) map[string]AvailableModel {
	t.Helper()
	out := map[string]AvailableModel{}
	for _, m := range ModelsFor(insts) {
		if m.Tool == "opencode" && m.Account == "kilo" {
			out[m.ID] = m
		}
	}
	return out
}

func TestKiloSessionLevels(t *testing.T) {
	for id, want := range map[string]string{
		"kilo/z-ai/glm-5.3:free":                      "standard",
		"kilo/nvidia/nemotron-3-ultra-550b-a55b:free": "standard",
		"kilo/meta/muse-ember-1.1:free":               "basic",
		KiloFreeRouter:                                "basic",
	} {
		if got := ResolveSessionLevel("opencode", id, "", nil); got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	// An unranked paid Kilo model has no level under OpenCode: naming it is
	// the caller's explicit choice, never an automatic pick's.
	if got := ResolveSessionLevel("opencode", "kilo/openai/gpt-5", "", nil); got != "" {
		t.Errorf("paid kilo model level = %q, want none", got)
	}
	// No spillover onto other tools or providers: a ZCode GLM the grid
	// retires, and a retired Zen model of the VL family, stay unranked.
	if got := ResolveSessionLevel("zcode", "account:some-plan/GLM-5.4", "", nil); got != "" {
		t.Errorf("zcode GLM-5.4 level = %q, want none", got)
	}
	if got := ResolveSessionLevel("opencode", "opencode/nemotron-3.5-super-vl-free", "", nil); got != "" {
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
		{ID: 1, MachineID: 10, Tool: "opencode", Capabilities: []byte(`{"models":["` + kiloDeclaredModels[0] + `","` + kiloDeclaredModels[1] + `"],` + repos + `}`)},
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
	standard := false
	for _, m := range got {
		if m.Rank > StandardRank {
			t.Errorf("offered kilo model %+v ranks above standard", m)
		}
		if (m.ID == kiloDeclaredModels[0] || m.ID == "glm-5.3") && m.Rank == StandardRank {
			standard = true
		}
	}
	if !standard {
		t.Fatalf("the Kilo GLM model is not offered at standard: %+v", got)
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
