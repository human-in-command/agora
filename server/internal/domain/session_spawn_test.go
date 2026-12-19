package domain

import "testing"

func TestParseActionLaunchLevel(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "empty object", raw: `{}`, want: ""},
		{name: "imposed model has no requested level", raw: `{"model":"basic-up-to-standard"}`, want: ""},
		{name: "invalid json", raw: `{not-json`, want: ""},
		{name: "canonical slug", raw: `{"level":"advanced","rank":30}`, want: "advanced"},
		{name: "uppercase trimmed slug", raw: `{"level":"  EXPERT "}`, want: "expert"},
		{name: "numeric string level", raw: `{"level":"10"}`, want: "basic"},
		{name: "level takes precedence over rank", raw: `{"level":"standard","rank":40}`, want: "standard"},
		{name: "up-to model launch preserves explicitly requested level", raw: `{"model":"basic-up-to-standard","level":"standard"}`, want: "standard"},
		{name: "fallback to rank when level empty", raw: `{"level":"","rank":50}`, want: "max"},
		{name: "sub-level notch rank resolves to tier", raw: `{"rank":29}`, want: "advanced"},
		{name: "unknown level and zero rank", raw: `{"level":"unknown","rank":0}`, want: ""},
		{name: "unknown level falls through to rank", raw: `{"level":"unknown","rank":20}`, want: "standard"},
		{name: "rank between tiers names no level", raw: `{"rank":25}`, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseActionLaunchLevel([]byte(tc.raw)); got != tc.want {
				t.Fatalf("ParseActionLaunchLevel(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestLaunchLevelKept(t *testing.T) {
	neon := `{"model":"gemini-4-neon-high","level":"advanced","rank":30}`
	cases := []struct {
		name, model, effort, raw, want string
	}{
		{"model reported without its effort", "gemini-4-neon", "", neon, "advanced"},
		{"model reported with the launch effort", "gemini-4-neon", "high", neon, "advanced"},
		{"same model keeps the level", "gemini-4-neon-high", "", neon, "advanced"},
		{"same model under another spelling", "google/Gemini-4-Neon-High", "", neon, "advanced"},
		{"model changed on the way", "gemini-4-neon-xhigh", "", neon, ""},
		{"no level in the launch", "gemini-4-neon-high", "", `{"model":"gemini-4-neon-high"}`, ""},
		{"no launch", "gemini-4-neon-high", "", ``, ""},
		{"effort read and the same", "claude-opus-5-5", "Medium", `{"model":"claude-opus-5-5","reasoning":"medium","level":"advanced"}`, "advanced"},
		{"effort read and changed", "claude-opus-5-5", "high", `{"model":"claude-opus-5-5","reasoning":"medium","level":"advanced"}`, ""},
		{"effort not read", "claude-opus-5-5", "", `{"model":"claude-opus-5-5","reasoning":"medium","level":"advanced"}`, "advanced"},
		{"max is never kept", "claude-fable-5-2", "", `{"model":"claude-fable-5-2","level":"max"}`, ""},
		{"launch without a model", "gemini-4-neon-high", "", `{"level":"advanced"}`, ""},
		{"launch on the tool's own pick", "gemini-4-neon-high", "", `{"model":"auto","level":"advanced"}`, ""},
	}
	for _, tc := range cases {
		if got := LaunchLevelKept("gemini", tc.model, tc.effort, []byte(tc.raw)); got != tc.want {
			t.Errorf("%s: LaunchLevelKept = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRankOfLaunchLevel(t *testing.T) {
	for level, want := range map[string]int{"": 0, "basic": BasicRank, "advanced": AdvancedRank, "expert": ExpertRank, "max": 0, "nonsense": 0} {
		if got := RankOfLaunchLevel(level); got != want {
			t.Errorf("RankOfLaunchLevel(%q) = %d, want %d", level, got, want)
		}
	}
}
