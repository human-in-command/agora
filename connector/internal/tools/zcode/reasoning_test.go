package zcode

// The model of a spawn goes with its reasoning level — without it, the engine
// refuses the creation ("Reasoning level is required for account:…/GLM-5.3",
// observed). Pure functions, on the settings returned by session/create.

import (
	"reflect"
	"testing"
)

func levels(vs ...string) []any {
	out := []any{}
	for _, v := range vs {
		out = append(out, map[string]any{"value": v, "label": v})
	}
	return out
}

func fakeSettings() map[string]any {
	return map[string]any{
		"model": map[string]any{
			"current": map[string]any{"providerId": "account:zai-individual-coding-plan", "modelId": "GLM-5.3",
				"options": map[string]any{"reasoningLevel": "max"}},
			"available": []any{
				map[string]any{"ref": map[string]any{"providerId": "account:zai-individual-coding-plan",
					"modelId": "GLM-5.3"}, "label": "GLM-5.3",
					"reasoning": map[string]any{"levels": levels("low", "high", "max"), "defaultLevel": "max"}},
				map[string]any{"ref": map[string]any{"providerId": "account:zai-individual-coding-plan",
					"modelId": "GLM-5.3-Flash"}, "label": "GLM-5.3-Flash",
					"reasoning": map[string]any{"levels": levels("disabled", "enabled")}},
				map[string]any{"ref": map[string]any{"providerId": "account:zai-start-plan",
					"modelId": "GLM-5.3-Flash"}, "label": "GLM-5.3-Flash",
					"reasoning": map[string]any{"levels": levels("low", "high")}},
				map[string]any{"ref": map[string]any{"providerId": "account:zai-individual-coding-plan",
					"modelId": "GLM-5.4"}, "label": "GLM-5.4",
					"reasoning": map[string]any{"levels": levels("low", "high", "max"), "defaultLevel": "high"}},
				map[string]any{"ref": map[string]any{"providerId": "local", "modelId": "sans-raisonnement"},
					"label": "x"},
			},
		},
		"thoughtLevel": map[string]any{"enabled": true, "current": "max", "defaultLevel": "max",
			"available": levels("low", "high", "max")},
	}
}

func TestSelectionAllowedRequestedLevel(t *testing.T) {
	s, fb, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3", "high")
	if err != nil {
		t.Fatal(err)
	}
	if fb != nil {
		t.Fatalf("allowed level must not trigger a fallback: %+v", fb)
	}
	expected := map[string]any{"providerId": "account:zai-individual-coding-plan", "modelId": "GLM-5.3",
		"options": map[string]any{"reasoningLevel": "high"}}
	if !reflect.DeepEqual(s, expected) {
		t.Fatalf("allowed requested level should go with the model: %v", s)
	}
}

// Without a requested level, keep the default announced by the engine for THIS model.
func TestSelectionWithoutLevelEngineDefault(t *testing.T) {
	s, fb, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3", "")
	if err != nil {
		t.Fatal(err)
	}
	if fb != nil {
		t.Fatalf("empty request must not trigger a fallback: %+v", fb)
	}
	if o, _ := s["options"].(map[string]any); o == nil || o["reasoningLevel"] != "max" {
		t.Fatalf("without requested level, expected engine default (max): %v", s)
	}
}

// Without an announced default and without a requested level: the last level of the list.
func TestSelectionDefaultLastLevel(t *testing.T) {
	s, fb, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3-Flash", "")
	if err != nil {
		t.Fatal(err)
	}
	if fb != nil {
		t.Fatalf("empty request must not trigger a fallback: %+v", fb)
	}
	if o, _ := s["options"].(map[string]any); o == nil || o["reasoningLevel"] != "enabled" {
		t.Fatalf("without default or requested level, expected last level (enabled): %v", s)
	}
}

// An unlisted requested effort must never escalate to max: resolve on the ordered
// scale to the highest allowed level <= requested, or the lowest allowed level.
func TestSelectionNonEscalatingFallback(t *testing.T) {
	cases := []struct {
		requested string
		want      string
	}{
		{requested: "medium", want: "low"},
		{requested: "xhigh", want: "high"},
		{requested: "minimal", want: "low"},
		{requested: "disabled", want: "low"},
		{requested: "none", want: "low"},
		{requested: "unknown", want: "low"},
	}
	for _, tc := range cases {
		s, fb, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3", tc.requested)
		if err != nil {
			t.Fatalf("requested %q: unexpected error: %v", tc.requested, err)
		}
		if o, _ := s["options"].(map[string]any); o == nil || o["reasoningLevel"] != tc.want {
			t.Fatalf("requested %q: got %v, want %q", tc.requested, s, tc.want)
		}
		if fb == nil || fb.Requested != tc.requested || fb.Chosen != tc.want || fb.Reason == "" {
			t.Fatalf("requested %q: expected fallback metadata with reason, got %+v", tc.requested, fb)
		}
	}
}

// Binary models (["disabled", "enabled"]): disabled/none -> disabled, any other
// effort -> enabled. Exact matches produce no fallback; mapped values report one.
func TestSelectionBinaryModelFallback(t *testing.T) {
	cases := []struct {
		requested    string
		want         string
		wantFallback bool
	}{
		{requested: "disabled", want: "disabled", wantFallback: false},
		{requested: "enabled", want: "enabled", wantFallback: false},
		{requested: "none", want: "disabled", wantFallback: true},
		{requested: "minimal", want: "enabled", wantFallback: true},
		{requested: "low", want: "enabled", wantFallback: true},
		{requested: "medium", want: "enabled", wantFallback: true},
		{requested: "high", want: "enabled", wantFallback: true},
		{requested: "xhigh", want: "enabled", wantFallback: true},
		{requested: "max", want: "enabled", wantFallback: true},
	}
	for _, tc := range cases {
		s, fb, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3-Flash", tc.requested)
		if err != nil {
			t.Fatalf("requested %q: unexpected error: %v", tc.requested, err)
		}
		if o, _ := s["options"].(map[string]any); o == nil || o["reasoningLevel"] != tc.want {
			t.Fatalf("requested %q: got %v, want %q", tc.requested, s, tc.want)
		}
		if (fb != nil) != tc.wantFallback {
			t.Fatalf("requested %q: fallback=%v, wantFallback=%v (%+v)", tc.requested, fb != nil, tc.wantFallback, fb)
		}
		if fb != nil && (fb.Requested != tc.requested || fb.Chosen != tc.want || fb.Reason == "") {
			t.Fatalf("requested %q: incomplete fallback metadata: %+v", tc.requested, fb)
		}
	}
}

// Pure level chooser edge cases: equivalent rank 0 (disabled/none), reverse-ordered
// allowed lists, unranked custom levels, and empty allowed lists.
func TestChooseReasoningLevelEdgeCases(t *testing.T) {
	cases := []struct {
		name         string
		allowed      []string
		defaultLevel string
		requested    string
		want         string
		wantFallback bool
	}{
		{
			name:         "empty allowed",
			allowed:      nil,
			defaultLevel: "max",
			requested:    "medium",
			want:         "",
			wantFallback: false,
		},
		{
			name:         "empty request uses valid defaultLevel",
			allowed:      []string{"low", "medium", "high"},
			defaultLevel: "medium",
			requested:    "",
			want:         "medium",
			wantFallback: false,
		},
		{
			name:         "empty request falls back to last when defaultLevel unlisted",
			allowed:      []string{"low", "high"},
			defaultLevel: "max",
			requested:    "",
			want:         "high",
			wantFallback: false,
		},
		{
			name:         "disabled maps to none at rank 0",
			allowed:      []string{"none", "low", "high"},
			defaultLevel: "high",
			requested:    "disabled",
			want:         "none",
			wantFallback: true,
		},
		{
			name:         "none maps to disabled at rank 0",
			allowed:      []string{"disabled", "low", "high"},
			defaultLevel: "high",
			requested:    "none",
			want:         "disabled",
			wantFallback: true,
		},
		{
			name:         "reverse-ordered allowed never escalates to max",
			allowed:      []string{"max", "high", "low"},
			defaultLevel: "max",
			requested:    "minimal",
			want:         "low",
			wantFallback: true,
		},
		{
			name:         "reverse-ordered allowed picks highest below requested",
			allowed:      []string{"max", "high", "low"},
			defaultLevel: "max",
			requested:    "medium",
			want:         "low",
			wantFallback: true,
		},
		{
			name:         "unranked custom allowed picks first as lowest",
			allowed:      []string{"custom_low", "custom_high"},
			defaultLevel: "custom_high",
			requested:    "medium",
			want:         "custom_low",
			wantFallback: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, fb := chooseReasoningLevel(tc.allowed, tc.defaultLevel, tc.requested)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if (fb != nil) != tc.wantFallback {
				t.Fatalf("fallback=%v, wantFallback=%v (%+v)", fb != nil, tc.wantFallback, fb)
			}
		})
	}
}

// A model without a reasoning level goes without options.
func TestSelectionModelWithoutReasoning(t *testing.T) {
	s, fb, err := modelSelection(fakeSettings(), "local/sans-raisonnement", "max")
	if err != nil {
		t.Fatal(err)
	}
	if fb != nil {
		t.Fatalf("model without reasoning levels must not report a fallback: %+v", fb)
	}
	if !reflect.DeepEqual(s, map[string]any{"providerId": "local", "modelId": "sans-raisonnement"}) {
		t.Fatalf("no options expected for a model without levels: %v", s)
	}
}

// An identifier without a provider: only one engine model may bear that name; two
// (two plans): refusal, never a random choice.
func TestSelectionWithoutProvider(t *testing.T) {
	s, _, err := modelSelection(fakeSettings(), "GLM-5.3", "")
	if err != nil || s["providerId"] != "account:zai-individual-coding-plan" {
		t.Fatalf("single GLM-5.3 should be selected: %v %v", s, err)
	}
	if _, _, err := modelSelection(fakeSettings(), "GLM-5.3-Flash", ""); err == nil {
		t.Fatal("two GLM-5.3-Flash (two plans) must be refused as ambiguous")
	}
}

// Spawn requests arrive in many spellings (case, dot vs dash, whitespace): they
// resolve to the engine's canonical ref. Best-match wins; a name served by two
// providers stays ambiguous, an unknown name stays refused.
func TestSelectionModelIDVariants(t *testing.T) {
	resolved := []struct {
		requested string
		provider  string
		model     string
	}{
		{"GLM-5.3", "account:zai-individual-coding-plan", "GLM-5.3"},
		{"glm-5.3", "account:zai-individual-coding-plan", "GLM-5.3"},
		{"glm-5-3", "account:zai-individual-coding-plan", "GLM-5.3"},
		{" GLM-5.3 ", "account:zai-individual-coding-plan", "GLM-5.3"},
		{"glm-5.4", "account:zai-individual-coding-plan", "GLM-5.4"},
		{"GLM-5-4", "account:zai-individual-coding-plan", "GLM-5.4"},
		{"account:zai-individual-coding-plan/glm-5.3", "account:zai-individual-coding-plan", "GLM-5.3"},
		{"account:zai-individual-coding-plan/glm-5-4", "account:zai-individual-coding-plan", "GLM-5.4"},
		{"account:zai-start-plan/glm-5.3-flash", "account:zai-start-plan", "GLM-5.3-Flash"},
		{"account:zai-individual-coding-plan / GLM-5.4", "account:zai-individual-coding-plan", "GLM-5.4"},
	}
	for _, tc := range resolved {
		s, _, err := modelSelection(fakeSettings(), tc.requested, "")
		if err != nil {
			t.Fatalf("requested %q: unexpected error: %v", tc.requested, err)
		}
		if s["providerId"] != tc.provider || s["modelId"] != tc.model {
			t.Fatalf("requested %q: got (%v, %v), want (%s, %s)", tc.requested, s["providerId"], s["modelId"], tc.provider, tc.model)
		}
	}
	for _, ambiguous := range []string{"glm-5.3-flash", "GLM-5-3-FLASH"} {
		if _, _, err := modelSelection(fakeSettings(), ambiguous, ""); err == nil {
			t.Fatalf("requested %q: two plans serve this model, must be refused as ambiguous", ambiguous)
		}
	}
	for _, unknown := range []string{"glm-9.9", "glm-53", "account:zai-individual-coding-plan/GLM-9", "zai/glm-5.3"} {
		if _, _, err := modelSelection(fakeSettings(), unknown, ""); err == nil {
			t.Fatalf("requested %q: absent from engine settings, must be refused", unknown)
		}
	}
}

func TestSelectionModelUnknownToEngine(t *testing.T) {
	if _, _, err := modelSelection(fakeSettings(), "zai/GLM-9", ""); err == nil {
		t.Fatal("model absent from engine settings must be refused")
	}
	if _, _, err := modelSelection(map[string]any{}, "zai/GLM-5.3", ""); err == nil {
		t.Fatal("settings without model list must be refused")
	}
}

// Without a requested model, a level alone: resolved with the same non-escalating
// fallback, and set only when different from the current level.
func TestLevelOnly(t *testing.T) {
	r := fakeSettings()
	if n, fb := levelOnly(r, "high"); n != "high" || fb != nil {
		t.Fatalf("allowed level different from current: got (%q, %+v)", n, fb)
	}
	for _, d := range []string{"", "max"} {
		if n, fb := levelOnly(r, d); n != "" || fb != nil {
			t.Fatalf("request %q: expected nothing to set without fallback, got (%q, %+v)", d, n, fb)
		}
	}
	if n, fb := levelOnly(r, "medium"); n != "low" || fb == nil {
		t.Fatalf("unlisted medium on [low, high, max]: expected (low, fallback), got (%q, %+v)", n, fb)
	}
	if n, fb := levelOnly(r, "xhigh"); n != "high" || fb == nil {
		t.Fatalf("unlisted xhigh on [low, high, max]: expected (high, fallback), got (%q, %+v)", n, fb)
	}
	// When the fallback resolves to the current level, no setThoughtLevel is needed
	// but the fallback is still reported so the connector can log it.
	r["thoughtLevel"].(map[string]any)["current"] = "high"
	if n, fb := levelOnly(r, "xhigh"); n != "" || fb == nil || fb.Chosen != "high" {
		t.Fatalf("fallback matching current level: expected (\"\", fallback->high), got (%q, %+v)", n, fb)
	}
}
