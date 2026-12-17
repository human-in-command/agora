package app

import (
	"slices"
	"strings"
	"testing"

	"agora/server/internal/domain"
)

// The OpenCode installation of a machine, declaring the models it offers: an
// empty list is what the connector declares when its catalogue reads nothing.
func opencodeDeclaring(models ...string) domain.Installation {
	caps := `{"models":[]}`
	if len(models) > 0 {
		quoted := make([]string, len(models))
		for i, m := range models {
			quoted[i] = `"` + m + `"`
		}
		caps = `{"models":[` + strings.Join(quoted, ",") + `]}`
	}
	return domain.Installation{ID: 1, MachineID: 10, Tool: "opencode", Capabilities: []byte(caps)}
}

func opencodeModels(models []domain.AvailableModel) []domain.AvailableModel {
	var out []domain.AvailableModel
	for _, m := range models {
		if m.Tool == "opencode" {
			out = append(out, m)
		}
	}
	return out
}

// A machine that declares the router gets it from the grid, under the identifier
// it declares, at standard (GH #403).
func TestResolveArbitrableModelsGivesTheFreeRouterWhereItIsDeclared(t *testing.T) {
	models := opencodeModels(resolveArbitrableModels([]domain.Installation{
		opencodeDeclaring(domain.OpenRouterFreeRouter, "openrouter/google/gemma-4-31b-it:free"),
	}))
	if len(models) != 1 {
		t.Fatalf("OpenCode models = %+v, want the router alone", models)
	}
	if m := models[0]; m.ID != domain.OpenRouterFreeRouter || m.Account != "openrouter" ||
		m.Rank != domain.BasicRank || m.UpToRank != domain.StandardRank || m.Effort != "" {
		t.Fatalf("router = %+v", m)
	}
	// The owner's choice moves it, by either of its names.
	for _, id := range []string{"free", domain.OpenRouterFreeRouter} {
		chosen := []domain.LevelModelChoice{{Tool: "opencode", Provider: "openrouter", LevelRank: domain.StandardRank, ModelID: id}}
		models := opencodeModels(resolveArbitrableModelsWithChoices([]domain.Installation{opencodeDeclaring(domain.OpenRouterFreeRouter)}, chosen, nil))
		if len(models) != 1 || models[0].ID != domain.OpenRouterFreeRouter || !models[0].ServesRank(domain.StandardRank) {
			t.Errorf("router chosen for standard by %q = %+v", id, models)
		}
	}
}

// A machine whose OpenCode does not declare the router changes nothing: the
// grid's bare "free" is never offered, for the connector would refuse it.
func TestResolveArbitrableModelsChangesNothingWithoutTheFreeRouter(t *testing.T) {
	for name, insts := range map[string][]domain.Installation{
		"other free models":         {opencodeDeclaring("openrouter/google/gemma-4-31b-it:free")},
		"an empty catalog":          {opencodeDeclaring()},
		"no catalog at all":         {{ID: 1, MachineID: 10, Tool: "opencode"}},
		"beside a declared catalog": {{ID: 1, MachineID: 10, Tool: "opencode"}, {ID: 2, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`)}},
	} {
		if models := opencodeModels(resolveArbitrableModels(insts)); len(models) != 0 {
			t.Errorf("%s: OpenCode models = %+v, want none", name, models)
		}
	}
	// With no installation at all, the whole grid is offered: less the bare "free".
	all := resolveArbitrableModels(nil)
	if i := slices.IndexFunc(all, func(m domain.AvailableModel) bool { return m.ID == "free" }); i >= 0 {
		t.Errorf("the bare name of the router is offered: %+v", all[i])
	}
	if i := slices.IndexFunc(all, func(m domain.AvailableModel) bool { return m.ID == "claude-sonnet-5-5" }); i < 0 {
		t.Errorf("the rest of the grid is no longer offered: %+v", all)
	}
	// What the owner adds follows the same rule: a paid OpenRouter model is never
	// offered, though nothing on the machine declares a catalog.
	paid := []domain.LevelModelChoice{{Tool: "opencode", Provider: "openrouter", LevelRank: domain.StandardRank, ModelID: "openrouter/openai/gpt-4o-mini"}}
	if models := opencodeModels(resolveArbitrableModelsWithChoices([]domain.Installation{opencodeDeclaring()}, paid, nil)); len(models) != 0 {
		t.Errorf("a paid OpenRouter model the owner adds is offered: %+v", models)
	}
}

// An unmarked OpenRouter account is excluded fail-closed on a ClientZDR project.
func TestResolveArbitrableModelsLeavesTheFreeRouterOutOfClientZDRProject(t *testing.T) {
	insts := []domain.Installation{opencodeDeclaring(domain.OpenRouterFreeRouter)}
	accounts := []domain.ToolAccount{{ID: 7, Provider: "openrouter"}}
	client := domain.ProjectMarks{ClientZDR: true}
	usable := domain.InstallationsForProject(insts, accounts, client)
	models := domain.ModelsOffered(resolveArbitrableModelsForAccounts(usable, accounts, nil, nil), usable, accounts, client, true)
	if len(models) != 0 {
		t.Fatalf("a client ZDR project is offered %+v", models)
	}
}
