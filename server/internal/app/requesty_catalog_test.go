package app

import (
	"testing"

	"agora/server/internal/domain"
)

// A machine whose OpenCode declares the Requesty whitelist models gets them
// from the grid under the identifiers it declares, every one at basic only.
// A non-whitelisted Requesty model the machine declares is never offered —
// only the zero-cost whitelist identifiers pass.
func TestResolveArbitrableModelsGivesTheRequestyWhitelistedModels(t *testing.T) {
	models := opencodeModels(resolveArbitrableModels([]domain.Installation{
		opencodeDeclaring(
			"requesty/google/gemma-4-31b-it",
			"requesty/nvidia/nemotron-3-ultra-550b-a55b",
			"requesty/nvidia/nemotron-3.5-lightning-30b-a3b",
			"requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning",
			"requesty/openai/gpt-5",
		),
	}))
	var requesty []domain.AvailableModel
	for _, m := range models {
		if m.ID == "requesty/openai/gpt-5" {
			t.Fatalf("a non-whitelisted Requesty model is offered: %+v", m)
		}
		if m.Account == "requesty" {
			requesty = append(requesty, m)
		}
	}
	if len(requesty) != 4 {
		t.Fatalf("requesty models = %+v, want the four whitelist models alone", requesty)
	}
	byID := map[string]domain.AvailableModel{}
	for _, m := range requesty {
		byID[m.ID] = m
	}
	for _, id := range []string{
		"requesty/google/gemma-4-31b-it",
		"requesty/nvidia/nemotron-3-ultra-550b-a55b",
		"requesty/nvidia/nemotron-3.5-lightning-30b-a3b",
		"requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning",
	} {
		m, ok := byID[id]
		if !ok {
			t.Errorf("no offered requesty model %q in %+v", id, requesty)
			continue
		}
		if m.Rank != domain.BasicRank || m.UpToRank != 0 {
			t.Errorf("requesty model %s = %+v, want basic only", id, m)
		}
	}
}

// A machine that does not declare a Requesty model gets none of its grid
// lines: the bare names are never offered, for the connector would refuse
// them.
func TestResolveArbitrableModelsWithoutRequestyModels(t *testing.T) {
	for name, insts := range map[string][]domain.Installation{
		"empty catalog":    {opencodeDeclaring()},
		"openrouter alone": {opencodeDeclaring(domain.OpenRouterFreeRouter)},
	} {
		for _, m := range opencodeModels(resolveArbitrableModels(insts)) {
			if m.Account == "requesty" {
				t.Errorf("%s: requesty model offered without declaration: %+v", name, m)
			}
		}
	}
}

// A free Requesty account never counts as ZDR: on a client project its
// models stay out, even when the owner marked the account as keeping no
// data.
func TestResolveArbitrableModelsLeavesRequestyOutOfClientZDRProject(t *testing.T) {
	insts := []domain.Installation{opencodeDeclaring("requesty/google/gemma-4-31b-it")}
	accounts := []domain.ToolAccount{{ID: 7, Provider: "requesty", BillingTier: domain.BillingTierFree, ZDR: domain.ZDRMarkYes}}
	client := domain.ProjectMarks{ClientZDR: true}
	usable := domain.InstallationsForProject(insts, accounts, client)
	models := domain.ModelsOffered(resolveArbitrableModelsForAccounts(usable, accounts, nil), usable, accounts, client, true)
	for _, m := range models {
		if m.Account == "requesty" {
			t.Fatalf("a client ZDR project is offered a Requesty model: %+v", m)
		}
	}
}
