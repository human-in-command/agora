package domain

import (
	"strings"
	"testing"
	"time"
)

func TestOpusLevelFollowsItsEffort(t *testing.T) {
	for effort, want := range map[string]string{
		"": "advanced", "low": "advanced", "medium": "advanced",
		"high": "expert", "xhigh": "expert", "max": "expert",
	} {
		if got := ResolveSessionLevel("claude-code", "claude-opus-5-5", effort, nil, nil); got != want {
			t.Errorf("opus at %q = %q, want %q", effort, got, want)
		}
		if got := ResolveSessionLevel("claude-code", "claude-fable-5-2", effort, nil, nil); got != "max" {
			t.Errorf("fable at %q = %q, want max", effort, got)
		}
	}
	if got := ResolveSessionLevel("claude-code", "claude-sonnet-5-5", "xhigh", nil, nil); got != "advanced" {
		t.Errorf("sonnet at xhigh = %q, want advanced", got)
	}
}

func TestExpertArbitrationPicksOpusAtHighEffort(t *testing.T) {
	a := NewDefaultArbiter()
	a.Unknown = map[string]bool{"openai": true}
	a.Suspended = map[string]bool{"google": true}
	expert := a.Choose(ShippedModels(), nil, ExpertRank, nil)
	if expert == nil || expert.Model.ID != "claude-opus-5-5" || expert.Model.Effort != "high" {
		t.Fatalf("expert = %+v, want opus at high", expert)
	}
	advanced := a.Choose(ShippedModels(), nil, AdvancedRank, nil)
	if advanced == nil || advanced.Model.ID != "claude-sonnet-5-5" || advanced.Model.Effort != "medium" {
		t.Fatalf("advanced = %+v, want sonnet at medium", advanced)
	}
}

func TestOpusEffortsHaveSeparateSettings(t *testing.T) {
	count := func(models []AvailableModel, rank int) int {
		n := 0
		for _, m := range models {
			if m.Tool == "claude-code" && m.ID == "claude-opus-5-5" && m.ServesRank(rank) {
				n++
			}
		}
		return n
	}
	highChoice := func(rank int) []LevelModelChoice {
		return []LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: rank, ModelID: "claude-opus-5-5-high"}}
	}
	highLegacyOff := []UserLevelOverride{{Tool: "claude-code", ModelID: "claude-opus-5-5-high", Rank: 0}}
	// Disabled, then chosen elsewhere: medium stays where it is.
	off := ApplyLevelChoices(ShippedModels(), nil, highLegacyOff)
	if count(off, ExpertRank) != 0 || count(off, AdvancedRank) != 1 {
		t.Fatal("disabling opus high must leave only opus medium, at advanced")
	}
	moved := ApplyLevelChoices(ShippedModels(), highChoice(StandardRank), nil)
	if count(moved, StandardRank) != 1 || count(moved, AdvancedRank) != 1 || len(moved) != len(ShippedModels()) {
		t.Fatal("choosing opus high for standard must not move opus medium nor add a model")
	}
	if got := ResolveSessionLevel("claude-code", "claude-opus-5-5", "xhigh", highChoice(StandardRank), nil); got != "standard" {
		t.Errorf("opus xhigh follows the choice of opus high, got %q", got)
	}
	// And the other way round.
	medium := []UserLevelOverride{{Tool: "claude-code", ModelID: "claude-opus-5-5", Rank: 0}}
	if got := ResolveSessionLevel("claude-code", "claude-opus-5-5", "high", nil, medium); got != "expert" {
		t.Errorf("disabling opus medium must not touch opus high, got %q", got)
	}

	// The level views name the entry by its settings id, and only one wins.
	a := NewDefaultArbiter()
	a.Unknown = map[string]bool{"openai": true}
	a.Suspended = map[string]bool{"google": true}
	choice := a.Choose(ShippedModels(), nil, ExpertRank, nil)
	found := false
	for _, c := range a.EvaluateLevelCandidates(ShippedModels(), nil, nil, nil, ExpertRank, choice, nil) {
		found = found || (c.ModelID == "claude-opus-5-5-high" && c.Selected)
	}
	if !found {
		t.Error("the expert candidates must show claude-opus-5-5-high as selected")
	}
}

func TestEffortVariantRankForTheMaxGuardrail(t *testing.T) {
	ch := []LevelModelChoice{{Tool: "claude-code", Provider: "anthropic", LevelRank: MaxRank, ModelID: "claude-opus-5-5-high"}}
	if r, ok := EffortVariantRank("claude-code", "claude-opus-5-5", "xhigh", ch, nil); !ok || r != MaxRank {
		t.Errorf("opus high chosen for max = %d %v", r, ok)
	}
	if _, ok := EffortVariantRank("claude-code", "claude-opus-5-5", "medium", ch, nil); ok {
		t.Error("opus medium has no entry of its own effort")
	}
	if r := ContinuationRank("claude-code", "claude-opus-5-5", "high", ch, nil); r != ExpertRank {
		t.Errorf("a continuation is never raised to max by a choice, got %d", r)
	}
	if r := ContinuationRank("claude-code", "claude-opus-5-5", "high", nil, nil); r != ExpertRank {
		t.Errorf("continuation of opus high = %d, want expert", r)
	}
	if r := ContinuationRank("claude-code", "unknown", "high", nil, nil); r != 0 {
		t.Errorf("continuation of an unknown model = %d, want 0", r)
	}
}

func TestLevelFallbackIsStated(t *testing.T) {
	if f := NewLevelFallback(ExpertRank, "claude-code", "claude-opus-5-5", "high", nil, nil, "x"); f != nil {
		t.Fatalf("the level is served, got %+v", f)
	}
	f := NewLevelFallback(ExpertRank, "claude-code", "claude-opus-5-5", "medium", nil, nil, "gemini-4-neon-xhigh (subscription saturated)")
	want := "Level expert requested, advanced obtained: gemini-4-neon-xhigh (subscription saturated)."
	if f.Line() != want {
		t.Fatalf("line = %q, want %q", f.Line(), want)
	}
	if got := (*LevelFallback)(nil).Line(); got != "" {
		t.Errorf("no fallback must say nothing, got %q", got)
	}
	if got := MentionHandoffChoice(&HandoffChoice{Level: "expert", Fallback: f}); !strings.HasPrefix(got, "level expert requested, advanced obtained") {
		t.Errorf("handoff mention = %q", got)
	}
	for _, kind := range []string{"launched", "successor"} {
		sheet := RenderWelcomeSheet(WelcomeData{Birth: WelcomeBirth{Kind: kind, LevelFallback: f}}, time.Now())
		if !strings.Contains(sheet, want) {
			t.Errorf("%s welcome sheet must state the fallback:\n%s", kind, sheet)
		}
	}

	a := NewDefaultArbiter()
	a.Unknown = map[string]bool{"openai": true}
	a.Suspended = map[string]bool{"anthropic": true}
	cands := a.EvaluateLevelCandidates(ShippedModels(), nil, nil, nil, ExpertRank, nil, func(string, string) bool { return false })
	why := LevelUnavailableReason(cands)
	for _, part := range []string{
		"claude-opus-5-5-high (subscription suspended)",
		"gemini-4-neon-xhigh (not offered on this machine)",
		"gpt-6.2-astra (subscription whose usage is unknown)",
	} {
		if !strings.Contains(why, part) {
			t.Errorf("reason %q lacks %q", why, part)
		}
	}
}

func TestLevelUnavailableReasonShortWhenTheMachineOffersNoModelOfTheLevel(t *testing.T) {
	a := NewDefaultArbiter()
	cands := a.EvaluateLevelCandidates(ShippedModels(), nil, nil, nil, ExpertRank, nil, func(string, string) bool { return false })
	if len(cands) == 0 {
		t.Fatal("expected candidates for the expert level")
	}
	for _, c := range cands {
		if c.Reason != "out_of_catalog" {
			t.Fatalf("candidate %q reason = %q, want out_of_catalog", c.ModelID, c.Reason)
		}
	}
	got := LevelUnavailableReason(cands)
	want := "no model of this level on this machine"
	if got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
	f := NewLevelFallback(ExpertRank, "claude-code", "claude-opus-5-5", "medium", nil, nil, got)
	if f == nil {
		t.Fatal("expected a level fallback")
	}
	full := "Level expert requested, advanced obtained: no model of this level on this machine."
	if got := f.Line(); got != full {
		t.Errorf("line = %q, want %q", got, full)
	}
}

func TestLevelUnavailableReasonKeepsTheListForOtherReasons(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{"saturated", "claude-opus-5-5-high (subscription saturated); gemini-4-neon-xhigh (subscription saturated)"},
		{"suspended", "claude-opus-5-5-high (subscription suspended); gemini-4-neon-xhigh (subscription suspended)"},
	}
	for _, tc := range cases {
		cands := []LevelCandidate{
			{ModelID: "claude-opus-5-5-high", Reason: tc.reason},
			{ModelID: "gemini-4-neon-xhigh", Reason: tc.reason},
		}
		if got := LevelUnavailableReason(cands); got != tc.want {
			t.Errorf("reason %q = %q, want %q", tc.reason, got, tc.want)
		}
	}
}

func TestNewLevelFallbackHonorsUpToAndOverrides(t *testing.T) {
	_, problems := instanceModels(t, map[string]string{
		"cursor-agent.json": `{"provider":"cursor","models":[
			{"model":"range-model","level":"basic","up_to":"advanced"}
		]}`,
	})
	if len(problems) != 0 {
		t.Fatalf("instanceModels problems: %v", problems)
	}

	// Covered by up_to without override: no false fallback warning.
	for _, rank := range []int{BasicRank, StandardRank, AdvancedRank} {
		if f := NewLevelFallback(rank, "cursor-agent", "range-model", "", nil, nil, "x"); f != nil {
			t.Errorf("rank %d covered by up_to: got unexpected fallback %+v", rank, f)
		}
	}
	// Above up_to (expert, max): genuine fallback warning.
	for _, rank := range []int{ExpertRank, MaxRank} {
		f := NewLevelFallback(rank, "cursor-agent", "range-model", "", nil, nil, "no higher model")
		if f == nil || f.Requested != LevelRoles[rank] || f.Obtained != "basic" {
			t.Errorf("rank %d above up_to: got %+v, want fallback from %s to basic", rank, f, LevelRoles[rank])
		}
	}

	// A choice for a level decides there: "no model" at standard makes it a
	// fallback to the base level.
	noneAtStandard := []LevelModelChoice{{Tool: "cursor-agent", LevelRank: StandardRank, ModelID: ""}}
	if f := NewLevelFallback(StandardRank, "cursor-agent", "range-model", "", noneAtStandard, nil, "x"); f == nil || f.Obtained != "basic" {
		t.Errorf("no model at standard: got %+v, want fallback to basic", f)
	}
	// Chosen for basic, the model keeps its default up_to range: no fallback at
	// standard.
	chosenBasic := []LevelModelChoice{{Tool: "cursor-agent", LevelRank: BasicRank, ModelID: "range-model"}}
	if f := NewLevelFallback(StandardRank, "cursor-agent", "range-model", "", chosenBasic, nil, "x"); f != nil {
		t.Errorf("chosen for basic on standard: unexpected fallback %+v", f)
	}

	// Disabling the model clears up_to as well.
	disabled := []UserLevelOverride{{Tool: "cursor-agent", ModelID: "range-model", Rank: 0}}
	if f := NewLevelFallback(BasicRank, "cursor-agent", "range-model", "", nil, disabled, "x"); f == nil || f.Obtained != "" {
		t.Errorf("disabled on basic: got %+v, want unranked fallback", f)
	}
}
