package app

import (
	"testing"

	"agora/server/internal/domain"
)

// A machine whose OpenCode declares the Kilo free models gets them from the
// grid under the identifiers it declares: GLM 5.3 and Nemotron 3 Ultra at
// standard, the free auto-router at basic up to standard. A paid Kilo model
// the machine declares is never offered — like OpenRouter, only the free
// identifiers pass.
func TestResolveArbitrableModelsGivesTheKiloFreeModels(t *testing.T) {
	models := opencodeModels(resolveArbitrableModels([]domain.Installation{
		opencodeDeclaring(
			"kilo/z-ai/glm-5.3:free",
			"kilo/nvidia/nemotron-3-ultra-550b-a55b:free",
			domain.KiloFreeRouter,
			"kilo/openai/gpt-5",
		),
	}))
	var kilo []domain.AvailableModel
	for _, m := range models {
		if m.ID == "kilo/openai/gpt-5" || m.ID == "kilo/z-ai/glm-5.3" {
			t.Fatalf("a paid Kilo model is offered: %+v", m)
		}
		if m.Account == "kilo" {
			kilo = append(kilo, m)
		}
	}
	if len(kilo) != 3 {
		t.Fatalf("kilo models = %+v, want GLM, Nemotron and the router alone", kilo)
	}
	byID := map[string]domain.AvailableModel{}
	for _, m := range kilo {
		byID[m.ID] = m
	}
	if m := byID["kilo/z-ai/glm-5.3:free"]; m.Rank != domain.StandardRank {
		t.Errorf("GLM kilo model = %+v, want standard", m)
	}
	if m := byID["kilo/nvidia/nemotron-3-ultra-550b-a55b:free"]; m.Rank != domain.StandardRank {
		t.Errorf("Nemotron kilo model = %+v, want standard", m)
	}
	if m := byID[domain.KiloFreeRouter]; m.Rank != domain.BasicRank || m.UpToRank != domain.StandardRank {
		t.Errorf("kilo router = %+v, want basic up to standard", m)
	}
}

// A machine that does not declare a Kilo model gets none of its grid lines:
// the bare names are never offered, for the connector would refuse them.
func TestResolveArbitrableModelsWithoutKiloModels(t *testing.T) {
	for name, insts := range map[string][]domain.Installation{
		"empty catalog":    {opencodeDeclaring()},
		"openrouter alone": {opencodeDeclaring(domain.OpenRouterFreeRouter)},
	} {
		for _, m := range opencodeModels(resolveArbitrableModels(insts)) {
			if m.Account == "kilo" {
				t.Errorf("%s: kilo model offered without declaration: %+v", name, m)
			}
		}
	}
}

// A free Kilo account never counts as ZDR: on a client project its models
// stay out, even when the owner marked the account as keeping no data.
func TestResolveArbitrableModelsLeavesKiloOutOfClientZDRProject(t *testing.T) {
	insts := []domain.Installation{opencodeDeclaring("kilo/z-ai/glm-5.3:free")}
	accounts := []domain.ToolAccount{{ID: 7, Provider: "kilo", BillingTier: domain.BillingTierFree, ZDR: domain.ZDRMarkYes}}
	client := domain.ProjectMarks{ClientZDR: true}
	usable := domain.InstallationsForProject(insts, accounts, client)
	models := domain.ModelsOffered(resolveArbitrableModelsForAccounts(usable, accounts, nil), usable, accounts, client, true)
	for _, m := range models {
		if m.Account == "kilo" {
			t.Fatalf("a client ZDR project is offered a Kilo model: %+v", m)
		}
	}
}
