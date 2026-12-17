package domain

import (
	"reflect"
	"strings"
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

func TestApplyLevelChoicesCoverWholeLevelBand(t *testing.T) {
	// A choice addresses a level, so the level's canonical rank AND its
	// sub-level notch (rank 19 is standard's notch) are set or cleared together;
	// clearing the rank bit alone still leaves the notch, and the level keeps
	// showing as served (#838).
	catalog := []AvailableModel{
		{ID: "mistral-large-4-0", Account: "mistral", Tool: "vibe", Rank: BasicRank, UpToRank: StandardRank},
		{ID: "mistral-medium-3.5", Account: "mistral", Tool: "vibe", Rank: BasicRank},
	}
	choices := []LevelModelChoice{{Tool: "vibe", Provider: "mistral", LevelRank: StandardRank, ModelID: "mistral-medium-3.5"}}
	got := ApplyLevelChoices(catalog, choices, nil)
	byID := map[string]AvailableModel{}
	for _, m := range got {
		byID[m.LevelID()] = m
	}
	large := byID["mistral-large-4-0"]
	if !large.ServesRank(BasicRank) || large.ServesRank(StandardRank) || large.ServesRank(StandardRank-1) {
		t.Fatalf("large must serve basic only: levels=%v serves20=%v serves19=%v",
			large.ServedLevels(), large.ServesRank(StandardRank), large.ServesRank(StandardRank-1))
	}
	if lv := large.ServedLevels(); !reflect.DeepEqual(lv, []int{BasicRank}) {
		t.Fatalf("large ServedLevels = %v, want [10]", lv)
	}
	medium := byID["mistral-medium-3.5"]
	if !medium.ServesRank(BasicRank) || !medium.ServesRank(StandardRank) || !medium.ServesRank(StandardRank-1) {
		t.Fatalf("medium must serve basic and the whole standard band, got %v", medium.ServedLevels())
	}
	if lv := medium.ServedLevels(); !reflect.DeepEqual(lv, []int{BasicRank, StandardRank}) {
		t.Fatalf("medium ServedLevels = %v, want [10 20]", lv)
	}
	// "no model" at a level clears the whole band too.
	for _, m := range ApplyLevelChoices(catalog,
		[]LevelModelChoice{{Tool: "vibe", Provider: "mistral", LevelRank: StandardRank, ModelID: ""}}, nil) {
		if m.ServesRank(StandardRank) || m.ServesRank(StandardRank-1) {
			t.Fatalf("%s still serves the standard band after 'no model': %v", m.LevelID(), m.ServedLevels())
		}
	}
	// The single-entry named-model path agrees — on this test's own grid lines,
	// never the shipped ones, which change with the catalog.
	instanceModels(t, map[string]string{
		"vibe.json": `{"provider":"mistral","models":[
			{"model":"mistral-large-4-0","level":"basic","up_to":"standard"},
			{"model":"mistral-medium-3.5","level":"basic"}]}`,
	})
	served := NamedModelServedLevels("vibe", "mistral-large-4-0", "", "mistral", choices, nil)
	if lv := (AvailableModel{LevelsServed: served}).ServedLevels(); !reflect.DeepEqual(lv, []int{BasicRank}) {
		t.Fatalf("NamedModelServedLevels(large) = %v, want [10]", lv)
	}
	served = NamedModelServedLevels("vibe", "mistral-medium-3.5", "", "mistral", choices, nil)
	if lv := (AvailableModel{LevelsServed: served}).ServedLevels(); !reflect.DeepEqual(lv, []int{BasicRank, StandardRank}) {
		t.Fatalf("NamedModelServedLevels(medium) = %v, want [10 20]", lv)
	}
}

// oldServedLevels is the served-levels display of a raw catalog entry before
// #838: the canonical levels its rank/up_to range covered.
func oldServedLevels(m AvailableModel) []int {
	r, u := LevelOfRank(m.Rank), LevelOfRank(m.UpToRank)
	var out []int
	for _, lv := range AllLevelRanks {
		if r > 0 && (lv == r || (lv > r && lv <= u && lv < MaxRank)) {
			out = append(out, lv)
		}
	}
	return out
}

func TestNoChoiceKeepsExactCatalogServedSet(t *testing.T) {
	// #838 promise: without any choice, every shipped grid line keeps exactly
	// the served set it had before — ServesRank identical to the raw entry for
	// every rank, and the same served levels.
	full := make([]AvailableModel, 0, len(modelGrid))
	for i := range modelGrid {
		full = append(full, modelGrid[i].model)
	}
	got := ApplyLevelChoices(full, nil, nil)
	if len(got) != len(full) {
		t.Fatalf("no choice: %d catalog lines in, %d out", len(full), len(got))
	}
	for i, raw := range full {
		m := got[i]
		for r := 1; r <= MaxRank+2; r++ {
			if m.ServesRank(r) != raw.ServesRank(r) {
				t.Fatalf("line %s/%s rank=%d upTo=%d: ServesRank(%d) = %v, raw catalog = %v",
					raw.Tool, raw.LevelID(), raw.Rank, raw.UpToRank, r, m.ServesRank(r), raw.ServesRank(r))
			}
		}
		if lv, old := m.ServedLevels(), oldServedLevels(raw); !reflect.DeepEqual(lv, old) {
			t.Fatalf("line %s/%s rank=%d upTo=%d: ServedLevels = %v, old display = %v",
				raw.Tool, raw.LevelID(), raw.Rank, raw.UpToRank, lv, old)
		}
	}
	// A model declared outside the grid, without choice: serves nothing, as before.
	off := ApplyLevelChoices([]AvailableModel{{ID: "totally-unknown-9000", Tool: "opencode", Account: "openrouter"}}, nil, nil)
	if len(off) != 1 || len(off[0].ServedLevels()) != 0 || off[0].ServesAny() {
		t.Fatalf("off-grid declared model must serve nothing without choice: %+v", off[0])
	}
}

func TestNamedModelResolvesWithinItsProvider(t *testing.T) {
	// "free" is a line of several opencode providers with different levels
	// (kilo: basic; openrouter: basic..standard): a named resolution scoped to a
	// provider must take that provider's line, never the other's. Own grid
	// lines, not the shipped ones.
	instanceModels(t, map[string]string{
		"opencode__openrouter.json": `{"provider":"openrouter","models":[{"model":"free","level":"basic","up_to":"standard"}]}`,
		"opencode__kilo.json":       `{"provider":"kilo","models":[{"model":"free","level":"basic"}]}`,
	})
	ro, okRO := gridLineForProvider("opencode", "openrouter", "free", "")
	ki, okKI := gridLineForProvider("opencode", "kilo", "free", "")
	if !okRO || !okKI {
		t.Fatalf("gridLineForProvider free: openrouter ok=%v kilo ok=%v", okRO, okKI)
	}
	if !strings.EqualFold(ro.Account, "openrouter") || !strings.EqualFold(ki.Account, "kilo") {
		t.Fatalf("scoped resolution leaked across providers: openrouter->%q kilo->%q", ro.Account, ki.Account)
	}
	if ro.Rank != BasicRank || ro.UpToRank != StandardRank || ki.Rank != BasicRank || ki.UpToRank != 0 {
		t.Fatalf("free lines: openrouter rank=%d upTo=%d (want 10/20), kilo rank=%d upTo=%d (want 10/0)",
			ro.Rank, ro.UpToRank, ki.Rank, ki.UpToRank)
	}
	sRO := NamedModelServedLevels("opencode", "free", "", "openrouter", nil, nil)
	sKI := NamedModelServedLevels("opencode", "free", "", "kilo", nil, nil)
	if lv := (AvailableModel{LevelsServed: sRO}).ServedLevels(); !reflect.DeepEqual(lv, []int{BasicRank, StandardRank}) {
		t.Fatalf("openrouter free served = %v, want [10 20]", lv)
	}
	if lv := (AvailableModel{LevelsServed: sKI}).ServedLevels(); !reflect.DeepEqual(lv, []int{BasicRank}) {
		t.Fatalf("kilo free served = %v, want [10]", lv)
	}
	// Without a provider, the plain resolution is unchanged (launch path).
	if _, ok := NamedModelEntry("opencode", "free", ""); !ok {
		t.Fatalf("unscoped NamedModelEntry(opencode, free) must still resolve")
	}
}

func TestOffGridDeclaredModelServesOnlyWhatAChoiceNames(t *testing.T) {
	// A declared model outside the grid loop has no catalog line: its served set
	// is a bare entry plus the choices/legacy rows — never a loosely matched
	// line of another tool or provider (which invented ranges, #838 panel diff).
	bare := []AvailableModel{{ID: "kilo/meta/muse-ember-1.1:free", Tool: "opencode", Account: "kilo"}}
	choices := []LevelModelChoice{{Tool: "opencode", Provider: "kilo", LevelRank: StandardRank, ModelID: "openrouter/meta/muse-ember-1.1:free"}}
	got := ApplyLevelChoices(bare, choices, nil)
	if lv := got[0].ServedLevels(); !reflect.DeepEqual(lv, []int{StandardRank}) {
		t.Fatalf("off-grid declared model named by a (bare-matching) choice: served %v, want [20]", lv)
	}
	// Same model, no choice: serves nothing, exactly as before #838.
	none := ApplyLevelChoices(bare, nil, nil)
	if len(none[0].ServedLevels()) != 0 {
		t.Fatalf("off-grid declared model without choice must serve nothing, got %v", none[0].ServedLevels())
	}
	// A name another tool/provider ranks must not leak in.
	other := []AvailableModel{{ID: "zai-glm-5-3", Tool: "vibe", Account: "mistral"}}
	if lv := ApplyLevelChoices(other, nil, nil)[0].ServedLevels(); len(lv) != 0 {
		t.Fatalf("zai-glm-5-3 declared on vibe/mistral must serve nothing without choice, got %v", lv)
	}
}
