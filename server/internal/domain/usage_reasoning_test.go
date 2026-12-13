package domain

import "testing"

func TestEffectiveMinuteReasoningAndModelHelpers(t *testing.T) {
	if got := BaseModelID("claude-sonnet-5-5-medium"); got != "claude-sonnet-5-5" {
		t.Fatalf("BaseModelID(claude-sonnet-5-5-medium) = %q, want claude-sonnet-5-5", got)
	}
	if got := BaseModelID("claude-opus-5-5-fast"); got != "claude-opus-5-5-fast" {
		t.Fatalf("BaseModelID(claude-opus-5-5-fast) = %q, want claude-opus-5-5-fast", got)
	}
	if got := ModelEffortSuffix("gemini-4-neon-XHIGH"); got != "xhigh" {
		t.Fatalf("ModelEffortSuffix(gemini-4-neon-XHIGH) = %q, want xhigh", got)
	}

	// Minute's own reasoning takes precedence over the session's current reasoning.
	if got := EffectiveMinuteReasoning("medium", "high", "claude-opus-4-6"); got != "medium" {
		t.Fatalf("minute reasoning precedence: got %q, want medium", got)
	}
	// Legacy minute (empty) falls back to session's current reasoning.
	if got := EffectiveMinuteReasoning("", "HIGH", "claude-opus-4-6"); got != "high" {
		t.Fatalf("legacy fallback to session reasoning: got %q, want high", got)
	}
	// When both minute and session reasoning are empty, fall back to model suffix.
	if got := EffectiveMinuteReasoning("", "", "gemini-4-neon-medium"); got != "medium" {
		t.Fatalf("fallback to model suffix: got %q, want medium", got)
	}
	// Unknown stays empty.
	if got := EffectiveMinuteReasoning("", "", "claude-opus-4-6"); got != "" {
		t.Fatalf("unknown reasoning: got %q, want empty", got)
	}
	// Multi-byte UTF-8 values are truncated by rune count (40), never mid-rune.
	longUTF8 := "é"
	for len([]rune(longUTF8)) < 45 {
		longUTF8 += "é"
	}
	if got := NormalizeUsageReasoning(longUTF8); len([]rune(got)) != 40 {
		t.Fatalf("NormalizeUsageReasoning UTF-8 rune len = %d, want 40", len([]rune(got)))
	}
}

func TestMatchesReasoningFilter(t *testing.T) {
	cases := []struct {
		level  string
		filter string
		want   bool
	}{
		{"high", "", true},
		{"high", "high", true},
		{"HIGH", "high", true},
		{"medium", "high", false},
		{"high", ">medium", true},
		{"xhigh", ">medium", true},
		{"max", ">medium", true},
		{"medium", ">medium", false},
		{"low", ">medium", false},
		{"", ">medium", false},
		{"high", ">=high", true},
		{"xhigh", ">=high", true},
		{"medium", ">=high", false},
		{"high", ">unknown", false},
	}
	for _, tc := range cases {
		if got := MatchesReasoningFilter(tc.level, tc.filter); got != tc.want {
			t.Errorf("MatchesReasoningFilter(%q, %q) = %v, want %v", tc.level, tc.filter, got, tc.want)
		}
	}
}

func TestBuildSessionReasoningSlices_MidLifeChangeAndLegacyFallback(t *testing.T) {
	samples := []UsageMinuteSample{
		// Legacy minute recorded before migration (empty reasoning) -> falls back to session ("high").
		{Bar: 0, Reasoning: "", Input: 100, Output: 20, Requests: 1},
		// Minute recorded at medium before switching to high.
		{Bar: 1, Reasoning: "medium", Input: 400, Output: 100, Requests: 2},
		// Minute recorded at high after switching.
		{Bar: 2, Reasoning: "high", Input: 700, Output: 180, Requests: 3},
	}
	slices := BuildSessionReasoningSlices(samples, "high", "claude-opus-4-6")
	if len(slices) != 2 {
		t.Fatalf("expected 2 reasoning slices, got %d (%+v)", len(slices), slices)
	}
	// Ordered by descending tokens: high (120 + 880 = 1000) before medium (500).
	if slices[0].Reasoning != "high" || slices[0].Tokens != 1000 || slices[0].Requests != 4 {
		t.Fatalf("unexpected first slice: %+v", slices[0])
	}
	if len(slices[0].Bars) != 2 || slices[0].Bars[0][0] != 0 || slices[0].Bars[1][0] != 2 {
		t.Fatalf("unexpected high bars: %+v", slices[0].Bars)
	}
	if slices[1].Reasoning != "medium" || slices[1].Tokens != 500 || slices[1].Requests != 2 {
		t.Fatalf("unexpected second slice: %+v", slices[1])
	}
	if len(slices[1].Bars) != 1 || slices[1].Bars[0][0] != 1 {
		t.Fatalf("unexpected medium bars: %+v", slices[1].Bars)
	}

	merged := MergeUsageBars(samples)
	if len(merged) != 3 || merged[0][0] != 0 || merged[1][0] != 1 || merged[2][0] != 2 {
		t.Fatalf("unexpected merged bars: %+v", merged)
	}
}

func TestBuildModelReasoningBreakdown_SplitsModelByLevel(t *testing.T) {
	// Session 1 ran claude-opus-4-6 at medium (500) then switched to high (1000).
	s1Slices := BuildSessionReasoningSlices([]UsageMinuteSample{
		{Bar: 0, Reasoning: "medium", Input: 500, Requests: 1},
		{Bar: 1, Reasoning: "high", Input: 1000, Requests: 2},
	}, "high", "claude-opus-4-6")
	// Session 2 ran claude-opus-4-6 only at medium (300), with a legacy minute.
	s2Slices := BuildSessionReasoningSlices([]UsageMinuteSample{
		{Bar: 0, Reasoning: "", Input: 300, Requests: 1},
	}, "medium", "claude-opus-4-6")
	// Session 3 ran gemini-4-neon-high (suffix encodes effort) with 400 tokens.
	s3Slices := BuildSessionReasoningSlices([]UsageMinuteSample{
		{Bar: 0, Reasoning: "", Input: 400, Requests: 1},
	}, "", "gemini-4-neon-high")

	got := BuildModelReasoningBreakdown([]UsageSessionModelInput{
		{Model: "claude-opus-4-6", SessionReasoning: "high", Slices: s1Slices, TotalTokens: 1500, TotalRequests: 3},
		{Model: "claude-opus-4-6", SessionReasoning: "medium", Slices: s2Slices, TotalTokens: 300, TotalRequests: 1},
		{Model: "gemini-4-neon-high", SessionReasoning: "", Slices: s3Slices, TotalTokens: 400, TotalRequests: 1},
	}, 12)

	if len(got) != 3 {
		t.Fatalf("expected 3 model x reasoning entries, got %d (%+v)", len(got), got)
	}
	if got[0].Name != "claude-opus-4-6" || got[0].Reasoning != "high" || got[0].Tokens != 1000 || got[0].Sessions != 1 {
		t.Fatalf("entry 0 = %+v, want claude-opus-4-6/high tokens=1000 sessions=1", got[0])
	}
	if got[1].Name != "claude-opus-4-6" || got[1].Reasoning != "medium" || got[1].Tokens != 800 || got[1].Sessions != 2 {
		t.Fatalf("entry 1 = %+v, want claude-opus-4-6/medium tokens=800 sessions=2", got[1])
	}
	if got[2].Name != "gemini-4-neon" || got[2].Reasoning != "high" || got[2].Tokens != 400 || got[2].Sessions != 1 {
		t.Fatalf("entry 2 = %+v, want gemini-4-neon/high tokens=400 sessions=1", got[2])
	}
}
