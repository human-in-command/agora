package domain

import (
	"testing"
	"time"
)

var shareModels = []AvailableModel{
	{ID: "a", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"},
	{ID: "g", Rank: StandardRank, Account: "google", Tool: "gemini"},
	{ID: "z", Rank: StandardRank, Account: "zai", Tool: "zcode"},
}

func filled(week float64) QuotaAccount {
	return QuotaAccount{Quotas: map[string]float64{"5h": week / 2, "week": week}}
}

func TestLaunchesGoToTheLeastFullForItsWeight(t *testing.T) {
	unread := QuotaAccount{}
	for name, tc := range map[string]struct {
		accounts map[string]QuotaAccount
		weights  map[string]LaunchWeight
		want     string
	}{
		"the least full":                       {map[string]QuotaAccount{"anthropic": filled(58), "google": filled(30)}, nil, "google"},
		"twice as often":                       {map[string]QuotaAccount{"anthropic": filled(58), "google": filled(30)}, map[string]LaunchWeight{"anthropic": WeightMore}, "anthropic"},
		"half as often":                        {map[string]QuotaAccount{"anthropic": filled(58), "google": filled(30)}, map[string]LaunchWeight{"google": WeightLess}, "anthropic"},
		"a month counts like a week":           {map[string]QuotaAccount{"anthropic": filled(40), "google": {Quotas: map[string]float64{"month": 50}}}, nil, "anthropic"},
		"nearly full, whatever the weight":     {map[string]QuotaAccount{"anthropic": filled(90), "google": filled(89)}, map[string]LaunchWeight{"anthropic": WeightMore, "google": WeightLess}, "google"},
		"nearly full rather than full":         {map[string]QuotaAccount{"anthropic": filled(99), "google": filled(100)}, map[string]LaunchWeight{"google": WeightMore}, "anthropic"},
		"never read: after those read":         {map[string]QuotaAccount{"anthropic": unread, "google": filled(80)}, nil, "google"},
		"never read rather than nearly full":   {map[string]QuotaAccount{"anthropic": unread, "google": filled(95)}, nil, "anthropic"},
		"never read, alone":                    {map[string]QuotaAccount{"anthropic": unread}, nil, "anthropic"},
		"equally full: the order of the lines": {map[string]QuotaAccount{"anthropic": filled(40), "google": filled(40)}, nil, "anthropic"},
	} {
		var models []AvailableModel
		for _, m := range shareModels {
			if _, ok := tc.accounts[m.Account]; ok {
				models = append(models, m)
			}
		}
		arb := NewDefaultArbiter()
		arb.Weights = tc.weights
		if c := arb.Choose(models, tc.accounts, StandardRank, nil); c == nil || c.Model.Account != tc.want {
			t.Errorf("%s: picked %+v, want %s", name, c, tc.want)
		}
	}
}

func TestAReadingHoldsUntilItsReset(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	acc := QuotaAccount{Quotas: map[string]float64{"week": 60}, Resets: map[string]*time.Time{"week": &reset}, Now: now}
	if f, known := acc.Filling(); !known || f != 60 {
		t.Fatalf("before the reset: %v (%v), want 60", f, known)
	}
	acc.Now = reset.Add(time.Minute)
	if _, known := acc.Filling(); known {
		t.Fatal("after the reset, the last reading says nothing")
	}
	acc.Quotas["5h"] = 10
	if f, known := acc.Filling(); !known || f != 10 {
		t.Fatalf("with another window: %v (%v), want 10", f, known)
	}
}

func TestSupervisedSubscriptionsNeedAKnownProject(t *testing.T) {
	accounts := []ToolAccount{{Provider: "anthropic"}, {Provider: "google", Supervised: true}}
	quotas := map[string]QuotaAccount{"anthropic": filled(80), "google": filled(5)}
	pick := func(arb Arbiter) string {
		if c := arb.Choose(shareModels[:2], quotas, StandardRank, nil); c != nil {
			return c.Model.Account
		}
		return ""
	}
	if got := pick(NewDefaultArbiter().ForProject(ProjectMarks{Name: "Site"}, accounts)); got != "google" {
		t.Errorf("known project: picked %q, want google", got)
	}
	unknown := NewDefaultArbiter().ForProject(ProjectMarks{NoProject: true}, accounts)
	if got := pick(unknown); got != "anthropic" {
		t.Errorf("no project: picked %q, want anthropic", got)
	}
	if got := pick(unknown.ToolNamed()); got != "google" {
		t.Errorf("no project, tool named: picked %q, want google", got)
	}
	if c := unknown.Fallback(shareModels[1:2], quotas, ExpertRank, nil); c != nil {
		t.Errorf("no project: fell back on %+v, want nothing", c)
	}
	windows := map[string][]QuotaWindow{}
	low := 5.0
	for _, prov := range []string{"anthropic", "google"} {
		windows[prov] = []QuotaWindow{{WindowName: "week", Utilization: &low, MeasuredAt: time.Now()}}
	}
	if c := unknown.ChooseCreditSwitchTarget(shareModels[:2], quotas, windows, StandardRank, time.Now()); c == nil || c.Model.Account != "anthropic" {
		t.Errorf("no project: switched to %+v, want anthropic", c)
	}
}

func TestParseLaunchWeight(t *testing.T) {
	for _, w := range []LaunchWeight{WeightLess, WeightNormal, WeightMore} {
		if got, refusal := ParseLaunchWeight(string(w)); refusal != nil || got != w {
			t.Errorf("%q = %q (%v)", w, got, refusal)
		}
	}
	for _, raw := range []string{"", "2", "MORE"} {
		if _, refusal := ParseLaunchWeight(raw); refusal == nil {
			t.Errorf("%q must be refused", raw)
		}
	}
}
