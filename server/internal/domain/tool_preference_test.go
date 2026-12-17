package domain

import "testing"

func offerOf(tool, account, id string, rank int) AvailableModel {
	return AvailableModel{ID: id, Rank: rank, Account: account, Tool: tool}
}

// The subscription and the model are chosen first; the tool comes after: the preferred one,
// the native one, the default order, never the alphabet.
func TestChoosePicksTheToolOfTheSubscription(t *testing.T) {
	local := []AvailableModel{
		offerOf("dsh", "local", "box/model-a", StandardRank),
		offerOf("opencode", "local", "box/model-a", StandardRank),
		offerOf("pi", "local", "box/model-a", StandardRank),
	}
	for name, tc := range map[string]struct {
		models    []AvailableModel
		preferred map[string]string
		want      string
	}{
		"the preferred tool":                    {local, map[string]string{"local": "opencode"}, "opencode"},
		"the lightest tool without preference":  {local, nil, "pi"},
		"a preferred tool that is not there":    {local[:2], map[string]string{"local": "vibe"}, "opencode"},
		"a preference on another subscription":  {local, map[string]string{"xai": "dsh"}, "pi"},
		"the native tool before the order":      {[]AvailableModel{offerOf("pi", "mistral", "mistral/m", StandardRank), offerOf("vibe", "mistral", "m", StandardRank)}, nil, "vibe"},
		"another model does not take the place": {[]AvailableModel{offerOf("opencode", "local", "box/model-a", StandardRank), offerOf("pi", "local", "box/model-b", StandardRank)}, nil, "opencode"},
	} {
		t.Run(name, func(t *testing.T) {
			arb := NewDefaultArbiter()
			arb.PreferredTools = tc.preferred
			got := arb.Choose(tc.models, nil, StandardRank, nil)
			if got == nil || got.Model.Tool != tc.want {
				t.Fatalf("choice %+v, want tool %q", got, tc.want)
			}
		})
	}
}

func TestFallbackPicksTheToolOfTheSubscription(t *testing.T) {
	arb := NewDefaultArbiter()
	arb.PreferredTools = PreferredToolsOf([]ToolAccount{{Provider: " Local ", PreferredTool: "open-code"}})
	got := arb.Fallback([]AvailableModel{
		offerOf("dsh", "local", "box/model-a", StandardRank),
		offerOf("opencode", "local", "box/model-a", StandardRank),
	}, nil, AdvancedRank, nil)
	if got == nil || got.Model.Tool != "opencode" {
		t.Fatalf("fallback %+v, want opencode", got)
	}
}
