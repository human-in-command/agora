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
			if ref := CheckProjectModel(p, tool, "claude-fable-5-2-high", markInsts); ref != nil {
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
	// The context of a project plays no part.
	for _, tags := range [][]string{nil, {ContextTagPersonal}, {ContextTagWork}} {
		p := ProjectIndexRepo{DisplayName: "Home", ContextTags: tags}.Marks()
		if ref := CheckProjectTool(p, "cursor-agent", markInsts, markAccounts); ref != nil {
			t.Fatalf("tags %v refused: %s", tags, ref.Why)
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
		ref := CheckProjectModel(clientProject, "cursor-agent", model, markInsts)
		if (ref != nil) != refused {
			t.Fatalf("model %q: refusal %+v, want refused=%v", model, ref, refused)
		}
	}
	if NeedsZDRModel(clientProject, "claude-code", "", markInsts) {
		t.Fatal("a tool that declares no model as not ZDR may pick its own")
	}
}

func TestProjectModelsServesLevelsFromDeclaredModels(t *testing.T) {
	insts := InstallationsForProject(markInsts, markAccounts, clientProject)
	models := ProjectModels(BuiltinModelCatalog, insts, markAccounts, nil)
	for _, m := range models {
		if m.Tool != "cursor-agent" || m.Account != "cursor" {
			t.Fatalf("unexpected model %+v", m)
		}
	}
	arb := NewDefaultArbiter().ForClientProject()
	for rank, want := range map[int]string{
		StandardRank: "claude-sonnet-5-5-medium",
		AdvancedRank: "claude-opus-5-5-medium",
		ExpertRank:   "claude-opus-5-5-high",
	} {
		choice := arb.Choose(models, nil, rank, nil, nil)
		if choice == nil || choice.Model.ID != want {
			t.Fatalf("rank %d: got %+v, want %s", rank, choice, want)
		}
		if f := NewLevelFallback(rank, "cursor-agent", want, "", nil, ""); f != nil {
			t.Fatalf("rank %d: spurious fallback %q", rank, f.Line())
		}
	}
	// The only model of the max level is declared as not ZDR.
	if choice := arb.Choose(models, nil, MaxRank, nil, nil); choice != nil {
		t.Fatalf("max level picked %+v, want none", choice)
	}
	if got := ProjectModels(BuiltinModelCatalog, nil, markAccounts, nil); len(got) != 0 {
		t.Fatalf("no installation, yet %d models", len(got))
	}
}

func TestParseZDRMark(t *testing.T) {
	for raw, want := range map[string]ZDRMark{"yes": ZDRMarkYes, " No ": ZDRMarkNo, "unknown": ZDRMarkUnknown} {
		if got, ok := ParseZDRMark(raw); !ok || got != want {
			t.Fatalf("ParseZDRMark(%q) = %q, %v", raw, got, ok)
		}
	}
	if _, ok := ParseZDRMark("maybe"); ok {
		t.Fatal("maybe is not a mark")
	}
}
