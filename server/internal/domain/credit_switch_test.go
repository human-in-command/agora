package domain

import (
	"testing"
	"time"
)

func TestCreditExhaustedNeedsAFullRecentMeasure(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	win := func(scope string, util float64, age time.Duration, reset *time.Time) QuotaWindow {
		return QuotaWindow{Scope: scope, WindowName: "5h", Utilization: &util, MeasuredAt: now.Add(-age), ResetsAt: reset}
	}
	for name, tc := range map[string]struct {
		w    QuotaWindow
		want bool
	}{
		"full and recent":       {win("", 100, time.Minute, &future), true},
		"full, no reset known":  {win("", 100, time.Minute, nil), true},
		"nearly full":           {win("", 99.9, time.Minute, &future), false},
		"full but old":          {win("", 100, 2*time.Hour, &future), false},
		"full but reset since":  {win("", 100, time.Minute, &past), false},
		"full in another scope": {win("fable", 100, time.Minute, &future), false},
	} {
		windows := []QuotaWindow{win("", 10, time.Minute, &future), tc.w}
		if tc.w.Scope == "" {
			windows = windows[1:]
		}
		if got := CreditExhausted(windows, []string{"", "opus"}, now) != nil; got != tc.want {
			t.Errorf("%s: exhausted = %v, want %v", name, got, tc.want)
		}
	}
}

func TestCreditHasRoom(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	win := func(name string, util float64, age time.Duration, reset *time.Time) QuotaWindow {
		return QuotaWindow{WindowName: name, Utilization: &util, MeasuredAt: now.Add(-age), ResetsAt: reset}
	}
	for name, tc := range map[string]struct {
		windows []QuotaWindow
		want    bool
	}{
		"at the limit":           {[]QuotaWindow{win("5h", 70, 0, nil)}, true},
		"just above":             {[]QuotaWindow{win("5h", 70.1, 0, nil)}, false},
		"one window too full":    {[]QuotaWindow{win("5h", 5, 0, nil), win("week", 90, 0, nil)}, false},
		"old measure":            {[]QuotaWindow{win("5h", 5, 2*time.Hour, nil)}, false},
		"full window reset":      {[]QuotaWindow{win("5h", 100, 2*time.Hour, &past), win("week", 20, 0, nil)}, true},
		"only a window reset":    {[]QuotaWindow{win("5h", 100, 2*time.Hour, &past)}, false},
		"never measured account": {nil, false},
	} {
		if got := CreditHasRoom(tc.windows, []string{""}, now); got != tc.want {
			t.Errorf("%s: room = %v, want %v", name, got, tc.want)
		}
	}
}

func TestMessageAwaitsSession(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	recent, old := now.Add(-time.Minute), now.Add(-2*time.Hour)
	if MessageAwaitsSession(nil, now) || MessageAwaitsSession(&old, now) || !MessageAwaitsSession(&recent, now) {
		t.Fatal("only a recent unanswered message awaits the session")
	}
}

func TestCreditSwitchAllowed(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	recent, old := now.Add(-20*time.Minute), now.Add(-2*time.Hour)
	for name, tc := range map[string]struct {
		h    CreditSwitchHistory
		want bool
	}{
		"never switched":        {CreditSwitchHistory{LaunchedByAgora: true}, true},
		"lineage switched":      {CreditSwitchHistory{LaunchedByAgora: true, LineageSwitched: true}, false},
		"not launched by Agora": {CreditSwitchHistory{}, false},
		"excluded":              {CreditSwitchHistory{LaunchedByAgora: true, Excluded: true}, false},
		"already relayed":       {CreditSwitchHistory{LaunchedByAgora: true, AlreadyRelayed: true}, false},
		"abandoned twice":       {CreditSwitchHistory{LaunchedByAgora: true, AbandonedCount: 2, LastAbandonedAt: &old}, false},
		"abandoned just now":    {CreditSwitchHistory{LaunchedByAgora: true, AbandonedCount: 1, LastAbandonedAt: &recent}, false},
		"abandoned long ago":    {CreditSwitchHistory{LaunchedByAgora: true, AbandonedCount: 1, LastAbandonedAt: &old}, true},
	} {
		if got := CreditSwitchAllowed(tc.h, now); got != tc.want {
			t.Errorf("%s: allowed = %v, want %v", name, got, tc.want)
		}
	}
}

func TestChooseCreditSwitchTargetKeepsTheLevel(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	windows := func(util float64) []QuotaWindow {
		return []QuotaWindow{{WindowName: "5h", Utilization: &util, MeasuredAt: now}}
	}
	arb := NewDefaultArbiter()
	arb.Positions = map[string]AccountPosition{"openai": PositionNamed}
	others := func(overrides []UserLevelOverride) []AvailableModel {
		var out []AvailableModel
		for _, m := range ApplyUserLevelOverrides(ShippedModels(), overrides, true) {
			if m.Account != "anthropic" {
				out = append(out, m)
			}
		}
		return out
	}
	pick := func(rank int, google, zai float64, overrides []UserLevelOverride) string {
		c := arb.ChooseCreditSwitchTarget(others(overrides), nil, map[string][]QuotaWindow{
			"google": windows(google), "zai": windows(zai), "openai": windows(0),
		}, rank, now)
		if c == nil {
			return ""
		}
		return c.Model.ID
	}
	if got := pick(ExpertRank, 20, 20, nil); got != "gemini-4-neon-xhigh" {
		t.Errorf("expert target = %q, want gemini-4-neon-xhigh", got)
	}
	// Only a weaker model has room: the session stays where it is.
	if got := pick(ExpertRank, 95, 5, nil); got != "" {
		t.Errorf("expert target with only a fast model free = %q, want none", got)
	}
	if got := pick(MaxRank, 5, 5, nil); got != "" {
		t.Errorf("max target = %q, want none", got)
	}
	if got := pick(0, 5, 5, nil); got != "" {
		t.Errorf("target of an unknown level = %q, want none", got)
	}
	// A model the owner disabled is never taken; one they ranked is.
	off := []UserLevelOverride{{Tool: "gemini", ModelID: "gemini-4-neon-xhigh", Rank: 0}}
	if got := pick(ExpertRank, 5, 5, off); got != "" {
		t.Errorf("expert target once disabled = %q, want none", got)
	}
	ranked := append(off, UserLevelOverride{Tool: "zcode", ModelID: "glm-5.4", Rank: ExpertRank})
	if got := pick(ExpertRank, 5, 5, ranked); got != "glm-5.4" {
		t.Errorf("expert target ranked by the owner = %q, want glm-5.4", got)
	}
}

func TestSwitchingSuspensions(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	got := SwitchingSuspensions([]ToolAccount{
		{Provider: "Anthropic", Suspended: true, SwitchesSessionsSince: &later},
		{Provider: "anthropic", Suspended: true, SwitchesSessionsSince: &at},
		{Provider: "google", Suspended: true},
		{Provider: "zai", Suspended: true, SwitchesSessionsSince: &at},
		{Provider: "zai", Suspended: true},
		{Provider: "openai"},
	})
	if len(got) != 1 || !got["anthropic"].Equal(at) {
		t.Fatalf("switching suspensions = %v, want anthropic since %v only", got, at)
	}
}
