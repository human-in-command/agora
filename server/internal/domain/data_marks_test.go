package domain

import (
	"strings"
	"testing"
)

var markCatalog = []byte(`{"models":[
	{"id":"auto","label":"Auto","default":true},
	{"id":"claude-opus-5-5-low","label":"Opus 5.5 Low"},
	{"id":"claude-opus-5-5-medium","label":"Opus 5.5"},
	{"id":"claude-opus-5-5-high","label":"Opus 5.5 High"},
	{"id":"claude-opus-5-5-high-fast","label":"Opus 5.5 High Fast"},
	{"id":"claude-sonnet-5-5-medium","label":"Sonnet 5.5"},
	{"id":"claude-sonnet-5-5-high","label":"Sonnet 5.5 High (NO ZDR)"},
	{"id":"claude-fable-5-2-high","label":"Fable 5.2 (NO ZDR)"}
]}`)

var (
	markInsts = []Installation{
		{ID: 1, MachineID: 10, Tool: "claude-code"},
		{ID: 2, MachineID: 10, Tool: "cursor-agent", Capabilities: markCatalog},
	}
	markAccounts = []ToolAccount{
		{ID: 1, Provider: "anthropic"},
		{ID: 2, Provider: "cursor", ZDR: ZDRMarkYes, Supervised: true},
	}
	clientProject = ProjectMarks{Name: "Client site", ClientZDR: true}
)

func TestProjectWithoutMarkAcceptsEverything(t *testing.T) {
	for _, p := range []ProjectMarks{{}, {Name: "Site"}} {
		if got := InstallationsForProject(markInsts, markAccounts, p); len(got) != len(markInsts) {
			t.Fatalf("%+v: kept %d installations, want all", p, len(got))
		}
		for _, tool := range []string{"claude-code", "cursor-agent", "codex"} {
			if ref := CheckProjectTool(p, tool, markInsts, markAccounts); ref != nil {
				t.Fatalf("%+v: %s refused: %s", p, tool, ref.Why)
			}
			if ref := CheckProjectModel(p, tool, "claude-fable-5-2-high", markInsts, markAccounts); ref != nil {
				t.Fatalf("%+v: model refused on %s: %s", p, tool, ref.Why)
			}
		}
	}
}

func TestClientProjectOnlyAcceptsSubscriptionsMarkedZDR(t *testing.T) {
	kept := InstallationsForProject(markInsts, markAccounts, clientProject)
	if len(kept) != 1 || kept[0].Tool != "cursor-agent" {
		t.Fatalf("kept %+v, want cursor-agent only", kept)
	}
	// Not said and no are both refused, an alias or an uninstalled tool included.
	for _, tool := range []string{"claude-code", "claude", "codex", "unknown-tool"} {
		ref := CheckProjectTool(clientProject, tool, markInsts, markAccounts)
		if ref == nil || ref.Code != CodeClientZDRRequired || ref.HTTPStatus() != 409 {
			t.Fatalf("%s: got %+v, want 409 client_zdr_required", tool, ref)
		}
	}
	if ref := CheckProjectTool(clientProject, "cursor", markInsts, markAccounts); ref != nil {
		t.Fatalf("cursor refused: %s", ref.Why)
	}
	// Two accounts of one provider: both must be marked.
	two := append([]ToolAccount{{ID: 3, Provider: "Cursor"}}, markAccounts...)
	if ref := CheckProjectTool(clientProject, "cursor-agent", markInsts, two); ref == nil {
		t.Fatal("an unmarked account of the provider must refuse it")
	}
	// The mark overrides the list of providers known to keep data.
	xai := []ToolAccount{{ID: 4, Provider: "xai", ZDR: ZDRMarkYes}}
	if ref := CheckProjectTool(clientProject, "grok", nil, xai); ref != nil {
		t.Fatalf("grok marked ZDR refused: %s", ref.Why)
	}
}

func TestProjectWithoutSupervisedSubscriptions(t *testing.T) {
	// The spaces of a project play no part.
	for _, spaces := range [][]string{nil, {"personal"}, {"work"}} {
		p := ProjectIndexRepo{DisplayName: "Home", Spaces: spaces}.Marks()
		if ref := CheckProjectTool(p, "cursor-agent", markInsts, markAccounts); ref != nil {
			t.Fatalf("spaces %v refused: %s", spaces, ref.Why)
		}
	}

	closed := ProjectIndexRepo{DisplayName: "Home", NoSupervised: true}.Marks()
	ref := CheckProjectTool(closed, "cursor-agent", markInsts, markAccounts)
	if ref == nil || ref.Code != CodeSupervisedRefused || ref.HTTPStatus() != 409 || !strings.Contains(ref.Why, "No supervised subscription") {
		t.Fatalf("got %+v, want 409 supervised_refused naming the setting", ref)
	}
	if ref := CheckProjectTool(closed, "claude-code", markInsts, markAccounts); ref != nil {
		t.Fatalf("claude-code refused: %s", ref.Why)
	}
	kept := InstallationsForProject(markInsts, markAccounts, closed)
	if len(kept) != 1 || kept[0].Tool != "claude-code" {
		t.Fatalf("kept %+v, want claude-code only", kept)
	}
	if ref := NoToolForProject(closed, "devbox"); ref.Code != CodeSupervisedRefused {
		t.Fatalf("got %+v, want supervised_refused", ref)
	}

	// Both marks at once: the only ZDR subscription is supervised.
	both := ProjectMarks{Name: "Both", ClientZDR: true, NoSupervised: true}
	if kept := InstallationsForProject(markInsts, markAccounts, both); len(kept) != 0 {
		t.Fatalf("kept %+v, want none", kept)
	}
	if ref := NoToolForProject(both, "devbox"); !strings.Contains(ref.Why, "ZDR and not supervised") {
		t.Fatalf("refusal %q does not say both", ref.Why)
	}
}

func TestClientProjectRefusesModelsDeclaredNotZDR(t *testing.T) {
	for model, refused := range map[string]bool{
		"claude-opus-5-5-high":     false,
		"claude-sonnet-5-5-medium": false,
		"claude-sonnet-5-5-high":   true,
		"claude-fable-5-2-high":    true,
		"claude-fable-5-2":         true, // the machine completes it
		"auto":                     true, // the tool may pick one
		"":                         true,
	} {
		ref := CheckProjectModel(clientProject, "cursor-agent", model, markInsts, markAccounts)
		if (ref != nil) != refused {
			t.Fatalf("model %q: refusal %+v, want refused=%v", model, ref, refused)
		}
	}
	if NeedsZDRModel(clientProject, "claude-code", "", markInsts, markAccounts) {
		t.Fatal("a tool that declares no model as not ZDR may pick its own")
	}
}

func TestClientProjectLevelsComeFromDeclaredModels(t *testing.T) {
	insts := InstallationsForProject(markInsts, markAccounts, clientProject)
	models := ModelsOffered(ModelsFor(insts), insts, markAccounts, clientProject, true)
	for _, m := range models {
		if m.Tool != "cursor-agent" || m.Account != "cursor" {
			t.Fatalf("unexpected model %+v", m)
		}
	}
	arb := NewDefaultArbiter()
	for rank, want := range map[int]string{
		AdvancedRank: "claude-sonnet-5-5-medium",
		ExpertRank:   "claude-opus-5-5-high",
	} {
		choice := arb.Choose(models, nil, rank, nil)
		if choice == nil || choice.Model.ID != want {
			t.Fatalf("rank %d: got %+v, want %s", rank, choice, want)
		}
		if f := NewLevelFallback(rank, "cursor-agent", want, "", nil, nil, ""); f != nil {
			t.Fatalf("rank %d: spurious fallback %q", rank, f.Line())
		}
	}
	// Cursor has no model of the standard level.
	if choice := arb.Choose(models, nil, StandardRank, nil); choice != nil {
		t.Fatalf("standard level picked %+v, want none", choice)
	}
	// The only model of the max level is declared as not ZDR.
	if choice := arb.Choose(models, nil, MaxRank, nil); choice != nil {
		t.Fatalf("max level picked %+v, want none", choice)
	}
	if got := ModelsOffered(ModelsFor(nil), nil, markAccounts, clientProject, true); len(got) != 0 {
		t.Fatalf("no installation, yet %d models", len(got))
	}
}

func TestMultiAccountInstallationFiltering(t *testing.T) {
	primaryID := int64(10)
	accounts := []ToolAccount{
		{ID: 10, Provider: "opencode", ZDR: ZDRMarkYes, Supervised: false},
		{ID: 11, Provider: "openrouter", ZDR: ZDRMarkNo, Supervised: false},
		{ID: 12, Provider: "openai", ZDR: ZDRMarkYes, Supervised: true},
	}
	insts := []Installation{
		{
			ID:            100,
			MachineID:     10,
			Tool:          "opencode",
			ToolAccountID: &primaryID,
			Capabilities:  []byte(`{"models":[{"id":"opencode/big-pickle"},{"id":"opencode/deepseek-v4.1-flash-free","zdr":false},{"id":"` + OpenRouterFreeRouter + `"}]}`),
			Accounts: []InstallationAccount{
				{InstallationID: 100, ToolAccountID: 10, Models: []byte(`["opencode/big-pickle","opencode/deepseek-v4.1-flash-free"]`)},
				{InstallationID: 100, ToolAccountID: 11, Models: []byte(`["` + OpenRouterFreeRouter + `"]`)},
				{InstallationID: 100, ToolAccountID: 12, Models: []byte(`["openai/gpt-5.3"]`)},
			},
		},
	}

	// InstallationsForProject filters inst.Accounts for ClientZDR, NoSupervised, and both.
	keptZDR := InstallationsForProject(insts, accounts, clientProject)
	if len(keptZDR) != 1 || len(keptZDR[0].Accounts) != 2 {
		t.Fatalf("ClientZDR kept %+v, want 1 installation with 2 ZDR accounts", keptZDR)
	}
	for _, ia := range keptZDR[0].Accounts {
		if ia.ToolAccountID == 11 {
			t.Fatalf("ClientZDR kept non-ZDR secondary account %d", ia.ToolAccountID)
		}
	}

	closed := ProjectMarks{Name: "Home", NoSupervised: true}
	keptUnsup := InstallationsForProject(insts, accounts, closed)
	if len(keptUnsup) != 1 || len(keptUnsup[0].Accounts) != 2 {
		t.Fatalf("NoSupervised kept %+v, want 1 installation with 2 unsupervised accounts", keptUnsup)
	}
	for _, ia := range keptUnsup[0].Accounts {
		if ia.ToolAccountID == 12 {
			t.Fatalf("NoSupervised kept supervised secondary account %d", ia.ToolAccountID)
		}
	}

	both := ProjectMarks{Name: "Strict", ClientZDR: true, NoSupervised: true}
	keptBoth := InstallationsForProject(insts, accounts, both)
	if len(keptBoth) != 1 || len(keptBoth[0].Accounts) != 1 || keptBoth[0].Accounts[0].ToolAccountID != 10 {
		t.Fatalf("ClientZDR+NoSupervised kept %+v, want only primary account 10", keptBoth)
	}

	// An installation whose bound accounts are all non-ZDR is dropped even if ToolAccountID points elsewhere.
	onlyNonZDR := []Installation{{
		ID:            101,
		MachineID:     10,
		Tool:          "opencode",
		ToolAccountID: &primaryID,
		Accounts:      []InstallationAccount{{InstallationID: 101, ToolAccountID: 11, Models: []byte(`["` + OpenRouterFreeRouter + `"]`)}},
	}}
	if got := InstallationsForProject(onlyNonZDR, accounts, clientProject); len(got) != 0 {
		t.Fatalf("all-non-ZDR installation kept: %+v", got)
	}
	if ref := CheckProjectTool(clientProject, "opencode", onlyNonZDR, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectTool(onlyNonZDR) = %+v, want 409 client_zdr_required", ref)
	}

	// ModelsOffered enforces p.accepts(m.Account, accounts) and capabilities.models[].zdr == false
	// even when the primary account of the installation is ZDR.
	offeredZDR := ModelsOffered(ModelsFor(keptZDR), keptZDR, accounts, clientProject, true)
	for _, m := range offeredZDR {
		if m.Account == "openrouter" {
			t.Fatalf("ModelsOffered(ClientZDR) leaked non-ZDR secondary account model: %+v", m)
		}
		if m.ID == "deepseek-v4.1-flash-free" {
			t.Fatalf("ModelsOffered(ClientZDR) leaked zdr=false model: %+v", m)
		}
	}

	// Supervised secondary account model must be excluded from ModelsOffered under NoSupervised.
	baseWithSupervised := append(ModelsFor(keptUnsup), AvailableModel{
		ID: "openai/gpt-5.3", Rank: StandardRank, Account: "openai", Tool: "opencode",
	})
	for _, m := range ModelsOffered(baseWithSupervised, keptUnsup, accounts, closed, false) {
		if m.Account == "openai" {
			t.Fatalf("ModelsOffered(NoSupervised) leaked supervised secondary account model: %+v", m)
		}
	}

	// CheckProjectTool / CheckProjectModel coherence on multi-account installations.
	if ref := CheckProjectTool(clientProject, "opencode", insts, accounts); ref != nil {
		t.Fatalf("CheckProjectTool(ClientZDR, opencode) refused tool with ZDR primary: %+v", ref)
	}
	if ref := CheckProjectModel(clientProject, "opencode", "opencode/big-pickle", insts, accounts); ref != nil {
		t.Fatalf("CheckProjectModel(ClientZDR, opencode/big-pickle) = %+v, want nil", ref)
	}
	if ref := CheckProjectModel(clientProject, "opencode", "opencode/deepseek-v4.1-flash-free", insts, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectModel(ClientZDR, zdr=false model) = %+v, want 409 client_zdr_required", ref)
	}
	if ref := CheckProjectModel(clientProject, "opencode", OpenRouterFreeRouter, insts, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectModel(ClientZDR, %s) = %+v, want 409 client_zdr_required", OpenRouterFreeRouter, ref)
	}
	// Explicit provider-prefixed out-of-grid model on an installation without hydrated Accounts.
	unhydrated := []Installation{{ID: 102, MachineID: 10, Tool: "opencode", ToolAccountID: &primaryID}}
	if ref := CheckProjectModel(clientProject, "opencode", "openrouter/meta/muse-ember-1.1:free", unhydrated, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectModel(ClientZDR, unhydrated prefixed model) = %+v, want 409 client_zdr_required", ref)
	}
	if ref := CheckProjectModel(closed, "opencode", "openai/gpt-5.3", unhydrated, accounts); ref == nil || ref.Code != CodeSupervisedRefused {
		t.Fatalf("CheckProjectModel(NoSupervised, unhydrated prefixed model) = %+v, want 409 supervised_refused", ref)
	}
	if !NeedsZDRModel(clientProject, "opencode", "", insts, accounts) {
		t.Fatal("NeedsZDRModel must require explicit model when installation has a non-ZDR secondary account")
	}
	if ref := CheckProjectModel(clientProject, "opencode", "auto", insts, accounts); ref == nil || ref.Code != CodeClientZDRRequired {
		t.Fatalf("CheckProjectModel(ClientZDR, auto) = %+v, want 409 client_zdr_required", ref)
	}

	if ref := CheckProjectTool(closed, "opencode", insts, accounts); ref != nil {
		t.Fatalf("CheckProjectTool(NoSupervised, opencode) refused tool with unsupervised primary: %+v", ref)
	}
	if ref := CheckProjectModel(closed, "opencode", "opencode/big-pickle", insts, accounts); ref != nil {
		t.Fatalf("CheckProjectModel(NoSupervised, opencode/big-pickle) = %+v, want nil", ref)
	}
	if ref := CheckProjectModel(closed, "opencode", "openai/gpt-5.3", insts, accounts); ref == nil || ref.Code != CodeSupervisedRefused {
		t.Fatalf("CheckProjectModel(NoSupervised, openai/gpt-5.3) = %+v, want 409 supervised_refused", ref)
	}
	if ref := CheckProjectModel(closed, "opencode", "auto", insts, accounts); ref == nil || ref.Code != CodeSupervisedRefused {
		t.Fatalf("CheckProjectModel(NoSupervised, auto) = %+v, want 409 supervised_refused", ref)
	}
}

func TestParseZDRMark(t *testing.T) {
	for raw, want := range map[string]ZDRMark{"yes": ZDRMarkYes, " No ": ZDRMarkNo} {
		if got, ok := ParseZDRMark(raw); !ok || got != want {
			t.Fatalf("ParseZDRMark(%q) = %q, %v", raw, got, ok)
		}
	}
	for _, raw := range []string{"unknown", "maybe", "", " "} {
		if got, ok := ParseZDRMark(raw); ok {
			t.Fatalf("ParseZDRMark(%q) = %q, true, want refused", raw, got)
		}
	}
	if got := ZDRMark("").Wire(); got != "no" {
		t.Fatalf("an unmarked account wires as %q, want no", got)
	}
}
