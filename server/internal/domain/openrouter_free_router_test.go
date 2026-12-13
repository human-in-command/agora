package domain

import (
	"testing"
	"time"

	"agora/shared/apiv3"
)

// OpenRouter's Free Models Router, ranked by the shipped grid (GH #403).

// The server offers what the connector's zero-cost rule lets through, and
// nothing else: a `:free` model, or the router.
func TestOfferModelAllowedAcceptsTheFreeRouter(t *testing.T) {
	for _, ok := range [][2]string{
		{"openrouter", "openrouter/google/gemma-4-31b-it:free"},
		{"openrouter", "nvidia/nemotron-3.5-super-vl:free"},
		{"OpenRouter", " OpenRouter/OpenRouter/Free "},
		{"anthropic", "claude-opus-5-5"},
		{"", "free"},
	} {
		if !OfferModelAllowed(ok[0], ok[1]) {
			t.Errorf("%s/%s refused", ok[0], ok[1])
		}
	}
	for _, no := range [][2]string{
		{"openrouter", "openrouter/openai/gpt-4o-mini"},
		{"openrouter", OpenRouterFreeRouter + "/paid"},
		{"openrouter", OpenRouterFreeRouter + ":paid"},
		{"openrouter", "free"}, // the name the grid gives it: what a machine declares completes it
		{"openrouter", ""},
	} {
		if OfferModelAllowed(no[0], no[1]) {
			t.Errorf("%s/%q accepted", no[0], no[1])
		}
	}
}

// freeRouterLine is the router as the shipped grid ranks it.
func freeRouterLine(t *testing.T) AvailableModel {
	t.Helper()
	for _, m := range ShippedModels() {
		if m.ID == "free" {
			return m
		}
	}
	t.Fatal("the shipped grid does not rank the free router")
	return AvailableModel{}
}

// One line, without effort, at basic up_to standard under OpenCode: it serves
// basic and standard (never advanced), and an owner's setting moves it like any model's.
func TestShippedGridRanksTheFreeRouterAtStandard(t *testing.T) {
	line := freeRouterLine(t)
	if line.Tool != "opencode" || line.Account != "openrouter" || line.Rank != BasicRank || line.UpToRank != StandardRank || line.Effort != "" || line.SettingsID != "" {
		t.Fatalf("router line = %+v", line)
	}
	if !line.ServesRank(BasicRank) || !line.ServesRank(StandardRank) || line.ServesRank(AdvancedRank) {
		t.Fatalf("router line ServesRank mismatch: basic=%v standard=%v advanced=%v",
			line.ServesRank(BasicRank), line.ServesRank(StandardRank), line.ServesRank(AdvancedRank))
	}
	for _, m := range ShippedModels() {
		if m.Tool == "opencode" && m.Account == "openrouter" && m.ID != "free" {
			t.Errorf("another OpenRouter OpenCode line in the grid: %+v", m)
		}
	}
	for tool, want := range map[string]string{"opencode": "basic", "open-code": "basic", "open_code": "basic"} {
		if got := ResolveSessionLevel(tool, OpenRouterFreeRouter, "", nil); got != want {
			t.Errorf("%s router = %q, want %q", tool, got, want)
		}
	}
	// The router has no effort variants: an effort changes nothing to its level.
	if got := ResolveSessionLevel("opencode", OpenRouterFreeRouter, "high", nil); got != "basic" {
		t.Errorf("router at high = %q, want basic", got)
	}
	if got := ModelRank("opencode", OpenRouterFreeRouter); got != BasicRank {
		t.Errorf("router rank = %d, want %d", got, BasicRank)
	}
	if got := ToolOfModel(OpenRouterFreeRouter); got != "opencode" {
		t.Errorf("the grid lists the router under %q, want opencode", got)
	}
	// The owner's settings name it by its declared identifier or by the grid's.
	moved := []UserLevelOverride{{Tool: "opencode", ModelID: "free", Rank: StandardRank}}
	if got := ResolveSessionLevel("opencode", OpenRouterFreeRouter, "", moved); got != "standard" {
		t.Errorf("router moved to standard = %q", got)
	}
	off := []UserLevelOverride{{Tool: "opencode", ModelID: OpenRouterFreeRouter, Rank: 0}}
	if got := ResolveSessionLevel("opencode", OpenRouterFreeRouter, "", off); got != "" {
		t.Errorf("a disabled router still has the level %q", got)
	}
}

// The name the grid gives resolves to what a machine declares, and to nothing
// else: a machine that does not declare the router changes nothing.
func TestFreeRouterResolvesToWhatTheMachineDeclares(t *testing.T) {
	declared := []string{"openrouter/google/gemma-4-31b-it:free", OpenRouterFreeRouter}
	if got := ResolveOfferModel("free", declared); got != OpenRouterFreeRouter {
		t.Errorf("the router resolves to %q", got)
	}
	if got := ResolveOfferModel("free", declared[:1]); got != "" {
		t.Errorf("the router resolves to %q while no machine declares it", got)
	}
}

// By level: serves basic and standard (via up_to), subject to OpenRouter quotas;
// never serves advanced.
func TestFreeRouterIsOfStandardAndOnlyAFallbackAtBasic(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	router := freeRouterLine(t)
	router.ID = OpenRouterFreeRouter // what the machine declares completes it
	basic := AvailableModel{ID: "claude-haiku-5-5", Rank: BasicRank, Account: "anthropic", Tool: "claude-code"}
	sonnet := AvailableModel{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"}
	accounts := func(anthropic, openrouter float64) map[string]QuotaAccount {
		return map[string]QuotaAccount{
			"anthropic":  {Provider: "anthropic", Quotas: map[string]float64{"5h": anthropic}, Now: now},
			"openrouter": {Provider: "openrouter", Quotas: map[string]float64{"day": openrouter}, Now: now},
		}
	}
	arb := NewDefaultArbiter()
	arb.AccountTiers = map[string]BillingTier{
		"openrouter": BillingTierFree,
		"anthropic":  BillingTierPaid,
	}
	models := []AvailableModel{basic, router}

	if c := arb.Choose(models, accounts(20, 10), StandardRank, nil); c == nil || c.Model.ID != OpenRouterFreeRouter {
		t.Fatalf("standard = %+v, want the router", c)
	}
	// Saturated, it comes after a model of the level whose subscription has room.
	if c := arb.Choose(append(models, sonnet), accounts(20, 100), StandardRank, nil); c == nil || c.Model.ID != "claude-sonnet-5-5" {
		t.Fatalf("standard with OpenRouter saturated = %+v, want the Anthropic model", c)
	}
	// At basic, both haiku and the router are candidates; the router wins when less full.
	if c := arb.Category(models, BasicRank, nil); len(c) != 2 {
		t.Fatalf("basic candidates = %+v, want basic model and router", c)
	}
	if c := arb.Choose(models, accounts(20, 10), BasicRank, nil); c == nil || c.Model.ID != OpenRouterFreeRouter {
		t.Fatalf("basic = %+v, want the router", c)
	}
	// Never a candidate at advanced.
	if c := arb.Category(models, AdvancedRank, nil); len(c) != 0 {
		t.Fatalf("advanced candidates = %+v, want none (openrouter free never serves advanced)", c)
	}
}

// OpenRouter does not guarantee zero data retention: the router follows its
// provider, and stays out of a project that requires it, by its folder or by the
// marks of a client project.
func TestFreeRouterStaysOutOfAProjectThatRequiresZDR(t *testing.T) {
	const repos = `"repositories":[{"name":"private-app","path":"/home/dev/private-app"}]`
	insts := []Installation{
		{ID: 1, MachineID: 10, Tool: "opencode", Capabilities: []byte(`{"models":["` + OpenRouterFreeRouter + `"],` + repos + `}`)},
		{ID: 2, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{` + repos + `}`)},
	}
	// The owner marks the Anthropic subscription as keeping no data; OpenRouter is
	// not marked.
	accounts := []ToolAccount{{ID: 7, Provider: "openrouter"}, {ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes}}
	// What a launch may pick once the installations a project accepts are chosen.
	offered := func(usable []Installation, p ProjectMarks) []AvailableModel {
		var out []AvailableModel
		for _, m := range ModelsOffered(ModelsFor(usable), usable, accounts, p, true) {
			if m.Tool == "opencode" && m.Account == "openrouter" {
				out = append(out, m)
			}
		}
		return out
	}
	router := offered(insts, ProjectMarks{})
	if len(router) != 1 || router[0].ID != "free" {
		t.Fatalf("without the requirement the router is offered: %+v", router)
	}
	if ModelGuaranteesZDR(router[0]) {
		t.Fatal("the router must not pass as guaranteeing zero data retention")
	}

	// By the folder: the installations a launch keeps, then each model.
	if kept := ZDRInstallations(insts, accounts); len(kept) != 1 || kept[0].Tool != "claude-code" {
		t.Fatalf("a folder that requires ZDR keeps %+v, want claude-code alone", kept)
	}
	if got := offered(ZDRInstallations(insts, accounts), ProjectMarks{}); len(got) != 0 {
		t.Fatalf("the router is offered on a folder that requires ZDR: %+v", got)
	}
	choices := []InventoryChoice{{MachineID: 10, Kind: ChoiceKindRepositoryZDR, Key: "/home/dev/private-app", State: ChoiceStateConfirmed}}
	if ref := CheckToolZDRAllowed("opencode", "private-app", "", insts, accounts, choices); ref == nil || ref.Code != apiv3.CodeZDRRequired {
		t.Fatalf("OpenCode on a folder that requires ZDR = %+v, want 422 zdr_required", ref)
	}
	// The level view says why.
	var seen bool
	for _, c := range NewDefaultArbiter().EvaluateLevelCandidates(ModelsFor(insts), nil, nil, StandardRank, nil, true, nil) {
		if c.ModelID != "free" {
			continue
		}
		seen = true
		if c.Eligible || c.Reason != "zdr_excluded" {
			t.Fatalf("router candidate = %+v, want ineligible zdr_excluded", c)
		}
	}
	if !seen {
		t.Fatal("the router is not a standard candidate")
	}

	// By the marks of a client project.
	client := ProjectMarks{Name: "Client site", ClientZDR: true}
	if kept := InstallationsForProject(insts, accounts, client); len(kept) != 1 || kept[0].Tool != "claude-code" {
		t.Fatalf("a client project keeps %+v, want claude-code alone", kept)
	}
	if got := offered(InstallationsForProject(insts, accounts, client), client); len(got) != 0 {
		t.Fatalf("the router is offered on a client project: %+v", got)
	}
	if ref := CheckProjectTool(client, "opencode", insts, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("OpenCode on a client project = %+v, want 409 client_zdr_required", ref)
	}
	// Without the requirement, nothing changes.
	for _, p := range []ProjectMarks{{}, {Name: "Site"}} {
		if got := offered(InstallationsForProject(insts, accounts, p), p); len(got) != 1 {
			t.Fatalf("%+v: the router is no longer offered: %+v", p, got)
		}
	}
}
