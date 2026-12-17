package app

import (
	"strings"
	"testing"

	"agora/server/internal/domain"
)

// #838: the PUT /api/v3/ui/model-selection/levels items are per-level choices —
// an id chooses the model, "" means "no model at this level", null restores.

func TestParseLevelChoiceInputs(t *testing.T) {
	modelID := func(s string) *string { return &s }

	upserts, resets, err := parseLevelChoiceInputs([]LevelChoiceInput{
		{Tool: "claude-code", Provider: "Anthropic", Rank: domain.StandardRank, ModelID: modelID("claude-sonnet-5-5")},
		{Tool: "claude-code", Provider: "anthropic", Rank: domain.ExpertRank, ModelID: modelID("")},
		{Tool: "opencode", Provider: "", Rank: domain.MaxRank, ModelID: nil},
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(upserts) != 2 || len(resets) != 1 {
		t.Fatalf("upserts=%d resets=%d, want 2 and 1", len(upserts), len(resets))
	}
	c := upserts[0]
	if c.Tool != "claude-code" || c.Provider != "anthropic" || c.LevelRank != domain.StandardRank || c.ModelID != "claude-sonnet-5-5" {
		t.Errorf("choice = %+v", c)
	}
	if upserts[1].ModelID != "" {
		t.Errorf("no-model choice = %+v, want empty model id", upserts[1])
	}
	if resets[0].Tool != "opencode" || resets[0].Provider != "" || resets[0].Rank != domain.MaxRank {
		t.Errorf("reset = %+v, want the wildcard max restore", resets[0])
	}

	// A blank tool or a rank outside the five levels is refused.
	for i, in := range []LevelChoiceInput{
		{Tool: "  ", Rank: domain.StandardRank, ModelID: modelID("m")},
		{Tool: "claude-code", Rank: 0, ModelID: modelID("m")},
		{Tool: "claude-code", Rank: 15, ModelID: modelID("m")},
		{Tool: "claude-code", Rank: 60, ModelID: modelID("m")},
	} {
		if _, _, err := parseLevelChoiceInputs([]LevelChoiceInput{in}); err == nil {
			t.Errorf("input %d must be refused: %+v", i, in)
		} else if !strings.Contains(err.Error(), "choices[0]") {
			t.Errorf("input %d error must name the item: %v", i, err)
		}
	}
}
