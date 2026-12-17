package domain

import (
	"reflect"
	"testing"
)

// #838, domain-only step: ApplyLevelChoices decides which models serve each level.
// Table of (catalog, choices, legacy rank-0 rows, level asked) -> models served.

func TestLevelsServedOfMatchesOldServesRank(t *testing.T) {
	for rank := 10; rank <= MaxRank; rank++ {
		for upTo := 0; upTo <= MaxRank; upTo++ {
			m := AvailableModel{Rank: rank, UpToRank: upTo}
			s := LevelsServedOf(rank, upTo)
			for asked := 0; asked <= MaxRank+2; asked++ {
				want := m.ServesRank(asked)
				got := s.Has(asked)
				if got != want {
					t.Fatalf("rank=%d upTo=%d asked=%d: LevelsServedOf.Has=%v, old ServesRank=%v", rank, upTo, asked, got, want)
				}
			}
		}
	}
}

func TestApplyLevelChoices(t *testing.T) {
	cat := func(id, account string, rank, upTo int) AvailableModel {
		return AvailableModel{ID: id, Account: account, Tool: "claude-code", Rank: rank, UpToRank: upTo}
	}
	choice := func(provider string, rank int, modelID string) LevelModelChoice {
		return LevelModelChoice{Tool: "claude-code", Provider: provider, LevelRank: rank, ModelID: modelID}
	}
	legacy0 := func(provider, modelID string) UserLevelOverride {
		return UserLevelOverride{Tool: "claude-code", Provider: provider, ModelID: modelID, Rank: 0}
	}

	catalog := []AvailableModel{
		cat("claude-sonnet-5-5", "anthropic", BasicRank, StandardRank), // basic..standard by default
		cat("claude-opus-5", "anthropic", AdvancedRank, 0),
		cat("claude-haiku-5", "anthropic", BasicRank, 0),
		cat("claude-sonnet-5-5", "openrouter", BasicRank, StandardRank), // same model, other subscription
		cat("gpt-5", "openai", StandardRank, 0),                         // another tool's provider, other tool below
	}
	otherTool := []AvailableModel{{ID: "claude-sonnet-5-5", Account: "anthropic", Tool: "codex", Rank: BasicRank}}

	cases := []struct {
		name    string
		models  []AvailableModel
		choices []LevelModelChoice
		legacy  []UserLevelOverride
		rank    int
		want    []string
	}{
		{
			name:    "1. a model chosen outside its range is served there, alone, and still serves its defaults",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", AdvancedRank, "claude-sonnet-5-5")},
			rank:    AdvancedRank,
			want:    []string{"claude-sonnet-5-5"}, // alone at advanced; opus loses it
		},
		{
			name:    "1b. same choice: its default levels still serve it",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", AdvancedRank, "claude-sonnet-5-5")},
			rank:    BasicRank,
			want:    []string{"claude-haiku-5", "claude-sonnet-5-5"},
		},
		{
			name:    "2. an untouched level gives exactly today's result",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", AdvancedRank, "claude-sonnet-5-5")},
			rank:    ExpertRank,
			want:    []string{}, // nothing serves expert by default
		},
		{
			name:    "2b. no choice at all: identical to the raw catalog",
			models:  catalog,
			choices: nil,
			rank:    StandardRank,
			want:    []string{"claude-sonnet-5-5", "gpt-5"},
		},
		{
			name:    "3. 'no model' empties that level only, on that subscription",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", BasicRank, "")},
			rank:    BasicRank,
			want:    []string{"claude-sonnet-5-5"}, // emptied on anthropic; openrouter's copy still serves basic
		},
		{
			name:    "3b. 'no model' leaves the other levels alone",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", BasicRank, "")},
			rank:    StandardRank,
			want:    []string{"claude-sonnet-5-5", "gpt-5"},
		},
		{
			name:    "4. a choice on one subscription changes nothing for another with the same tool",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", AdvancedRank, "claude-sonnet-5-5")},
			rank:    AdvancedRank,
			want:    []string{"claude-sonnet-5-5"},
		},
		{
			name:    "4b. nor for another tool (same model id, other tool untouched)",
			models:  append(append([]AvailableModel{}, catalog...), otherTool...),
			choices: []LevelModelChoice{{Tool: "codex", Provider: "openai", LevelRank: StandardRank, ModelID: "claude-sonnet-5-5"}},
			rank:    StandardRank,
			want:    []string{"claude-sonnet-5-5", "gpt-5"}, // codex's sonnet is on anthropic account; codex choice does not touch claude-code
		},
		{
			name:   "5. the same model chosen at two levels, then one restored",
			models: catalog,
			choices: []LevelModelChoice{
				choice("anthropic", AdvancedRank, "claude-sonnet-5-5"),
				choice("anthropic", ExpertRank, "claude-sonnet-5-5"),
			},
			rank: ExpertRank,
			want: []string{"claude-sonnet-5-5"},
		},
		{
			name:    "5b. after restoring expert (no row), expert is back to default",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", AdvancedRank, "claude-sonnet-5-5")},
			rank:    ExpertRank,
			want:    []string{},
		},
		{
			name:   "6. an exact provider choice wins over the wildcard",
			models: catalog,
			choices: []LevelModelChoice{
				choice("", BasicRank, "claude-haiku-5"),              // wildcard: haiku for basic everywhere
				choice("openrouter", BasicRank, "claude-sonnet-5-5"), // exact: sonnet for openrouter's basic
			},
			rank: BasicRank,
			want: []string{"claude-haiku-5", "claude-sonnet-5-5"}, // both appear: anthropic takes the wildcard, openrouter the exact
		},
		{
			name:    "7. a chosen model missing from the catalog stays a candidate",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", ExpertRank, "claude-fable-9")},
			rank:    ExpertRank,
			want:    []string{"claude-fable-9"},
		},
		{
			name: "8. two efforts of the same model are two distinct entries",
			models: []AvailableModel{
				{ID: "glm-5.3", Account: "zai", Tool: "zcode", Rank: StandardRank, SettingsID: "glm-5.3|high"},
				{ID: "glm-5.3", Account: "zai", Tool: "zcode", Rank: StandardRank, SettingsID: "glm-5.3|low", Effort: "low"},
			},
			choices: []LevelModelChoice{{Tool: "zcode", Provider: "zai", LevelRank: AdvancedRank, ModelID: "glm-5.3|high"}},
			rank:    AdvancedRank,
			want:    []string{"glm-5.3|high"}, // only the high-effort entry, not the low one
		},
		{
			name:   "9. an old rank=0 row still removes the model",
			models: catalog,
			legacy: []UserLevelOverride{legacy0("anthropic", "claude-haiku-5")},
			rank:   BasicRank,
			want:   []string{"claude-sonnet-5-5"},
		},
		{
			name:    "9b. a choice naming it lifts the rank=0 row",
			models:  catalog,
			choices: []LevelModelChoice{choice("anthropic", ExpertRank, "claude-haiku-5")},
			legacy:  []UserLevelOverride{legacy0("anthropic", "claude-haiku-5")},
			rank:    ExpertRank,
			want:    []string{"claude-haiku-5"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// One model id can sit on several subscriptions: compare the set of
			// served model ids, deduplicated.
			got := ServedLevelIDs(ApplyLevelChoices(tc.models, tc.choices, tc.legacy), tc.rank)
			seen := map[string]bool{}
			deduped := []string{}
			for _, id := range got {
				if !seen[id] {
					seen[id] = true
					deduped = append(deduped, id)
				}
			}
			if !reflect.DeepEqual(deduped, tc.want) {
				t.Fatalf("rank %d: served %v, want %v", tc.rank, deduped, tc.want)
			}
		})
	}
}

func TestMaxGuardRankWithChoices(t *testing.T) {
	// 10a. a model whose catalog level is max still asks for confirmation, even
	// when also chosen for a lower level.
	maxModel := AvailableModel{ID: "claude-fable-9", Account: "anthropic", Tool: "claude-code", Rank: MaxRank}
	withChoice := ApplyLevelChoices([]AvailableModel{maxModel},
		[]LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: StandardRank, ModelID: "claude-fable-9"}}, nil)
	if got := MaxGuardRank(withChoice[0], StandardRank); got != MaxRank {
		t.Fatalf("max-catalog model chosen for standard: guard rank = %d, want %d", got, MaxRank)
	}
	// 10b. a model chosen for level max counts as max when max is requested.
	low := AvailableModel{ID: "claude-sonnet-5-5", Account: "anthropic", Tool: "claude-code", Rank: StandardRank}
	chosenMax := ApplyLevelChoices([]AvailableModel{low},
		[]LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: MaxRank, ModelID: "claude-sonnet-5-5"}}, nil)
	if got := MaxGuardRank(chosenMax[0], MaxRank); got != MaxRank {
		t.Fatalf("model chosen for max, max requested: guard rank = %d, want %d", got, MaxRank)
	}
	if got := MaxGuardRank(chosenMax[0], StandardRank); got == MaxRank {
		t.Fatalf("model chosen for max must not count as max at standard: got %d", got)
	}
}

func TestMaxGuardRankStartsFromCatalogRank(t *testing.T) {
	// "No model" at max, or a legacy rank-0 row, must not lift the confirmation
	// on a hand-named max-catalog model: the guard starts from the catalog rank.
	maxModel := AvailableModel{ID: "claude-fable-9", Account: "anthropic", Tool: "claude-code", Rank: MaxRank}
	emptied := ApplyLevelChoices([]AvailableModel{maxModel},
		[]LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: MaxRank, ModelID: ""}}, nil)
	if emptied[0].ServesRank(MaxRank) {
		t.Fatalf("'no model' at max must empty the level")
	}
	if got := MaxGuardRank(emptied[0], MaxRank); got != MaxRank {
		t.Fatalf("guard after 'no model' at max = %d, want %d (catalog rank)", got, MaxRank)
	}
	disabled := ApplyLevelChoices([]AvailableModel{maxModel}, nil,
		[]UserLevelOverride{{Tool: "claude-code", Provider: "anthropic", ModelID: "claude-fable-9", Rank: 0}})
	if disabled[0].ServesRank(MaxRank) {
		t.Fatalf("legacy rank-0 must remove the model from serving")
	}
	if got := MaxGuardRank(disabled[0], MaxRank); got != MaxRank {
		t.Fatalf("guard after legacy rank-0 = %d, want %d (catalog rank)", got, MaxRank)
	}
	// A chosen model missing from the catalog counts as max once one of its
	// chosen levels is max.
	missing := ApplyLevelChoices(nil,
		[]LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: MaxRank, ModelID: "claude-fable-9"}}, nil)
	if len(missing) != 1 || !missing[0].ServesRank(MaxRank) {
		t.Fatalf("missing chosen model must serve max, got %+v", missing)
	}
	if got := MaxGuardRank(missing[0], MaxRank); got != MaxRank {
		t.Fatalf("missing-from-catalog chosen at max: guard = %d, want %d", got, MaxRank)
	}
}

func TestWildcardProviderChoice(t *testing.T) {
	// A wildcard (provider "") choice naming a model applies only to the
	// providers offering it; a wildcard "no model" applies to all of them.
	catalog := []AvailableModel{
		{ID: "claude-sonnet-5-5", Account: "anthropic", Tool: "claude-code", Rank: BasicRank, UpToRank: StandardRank},
		{ID: "claude-haiku-5", Account: "anthropic", Tool: "claude-code", Rank: StandardRank},
		{ID: "gpt-5", Account: "openai", Tool: "claude-code", Rank: StandardRank}, // does not offer sonnet
	}
	servedAt := func(models []AvailableModel, rank int) map[string][]string {
		out := map[string][]string{}
		for _, m := range models {
			if m.ServesRank(rank) {
				out[m.Account] = append(out[m.Account], m.LevelID())
			}
		}
		return out
	}
	got := ApplyLevelChoices(catalog,
		[]LevelModelChoice{{Tool: "claude-code", Provider: "", LevelRank: StandardRank, ModelID: "claude-sonnet-5-5"}}, nil)
	s := servedAt(got, StandardRank)
	if len(s["anthropic"]) != 1 || s["anthropic"][0] != "claude-sonnet-5-5" {
		t.Fatalf("anthropic at standard: %v, want only claude-sonnet-5-5", s["anthropic"])
	}
	if len(s["openai"]) != 1 || s["openai"][0] != "gpt-5" {
		t.Fatalf("openai at standard must keep its catalog default gpt-5, got %v", s["openai"])
	}
	got2 := ApplyLevelChoices(catalog,
		[]LevelModelChoice{{Tool: "claude-code", Provider: "", LevelRank: ExpertRank, ModelID: ""}}, nil)
	for _, m := range got2 {
		if m.ServesRank(ExpertRank) {
			t.Fatalf("wildcard 'no model' at expert must empty it for provider %s, still served by %s", m.Account, m.LevelID())
		}
	}
}
