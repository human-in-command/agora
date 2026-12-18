package domain

import (
	"testing"
	"time"
)

func TestStoredChoiceNeedsArbitration(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	paused := ToolAccount{ID: 1, Provider: "grok", Type: "api_key", BillingTier: BillingTierFree,
		Capabilities: WriteAccountBackoff(nil, &AccountBackoff{N: 1, Until: now.Add(time.Hour), Reason: "usage limit reached"})}
	suspended := ToolAccount{ID: 2, Provider: "claude", Suspended: true}
	healthy := ToolAccount{ID: 3, Provider: "codex"}
	accounts := []ToolAccount{paused, suspended, healthy}

	cases := []struct {
		name, choice, provider string
		want                   bool
	}{
		{"paused free account", ChoiceOdea, "grok", true},
		{"suspended account", ChoiceOdea, "Claude", true},
		{"healthy account", ChoiceOdea, "codex", false},
		{"requester imposed it", ChoiceRequester, "grok", false},
		{"no provider known", ChoiceOdea, "", false},
	}
	for _, c := range cases {
		if got := StoredChoiceNeedsArbitration(c.choice, c.provider, accounts, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if got := StoredChoiceNeedsArbitration(ChoiceOdea, "grok", accounts, now.Add(2*time.Hour)); got {
		t.Error("a pause that ended must not force a new arbitration")
	}
}

func TestChoiceOfMapAndHandoffLaunchChoice(t *testing.T) {
	t.Parallel()
	if ChoiceOfMap(map[string]any{"choice": "odea"}) != ChoiceOdea || ChoiceOfMap(map[string]any{}) != ChoiceRequester {
		t.Fatal("choice must be odea only when stored as such")
	}
	if HandoffLaunchChoice(false) != ChoiceOdea || HandoffLaunchChoice(true) != ChoiceRequester {
		t.Fatal("an explicit tool or model is the requester's choice")
	}
}
