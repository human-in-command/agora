package domain

import (
	"testing"
	"time"
)

func TestUnknownFillings(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	window := func(account int64, used float64, reset time.Duration) QuotaWindow {
		at := now.Add(reset)
		return QuotaWindow{ToolAccountID: account, WindowName: "week", Utilization: &used, ResetsAt: &at}
	}
	plan := func(id int64, provider string) ToolAccount {
		return ToolAccount{ID: id, Provider: provider, Type: "subscription"}
	}
	for _, c := range []struct {
		name     string
		accounts []ToolAccount
		quotas   []QuotaWindow
		unknown  map[string]bool // what is said of these providers
	}{
		{"no account declared yet", nil, nil, map[string]bool{"anthropic": false, "openai": false}},
		{"one read, the other not", []ToolAccount{plan(1, "anthropic"), plan(2, "openai")},
			[]QuotaWindow{window(1, 0, time.Hour)}, map[string]bool{"anthropic": false, "openai": true, "mistral": true}},
		{"the only subscription", []ToolAccount{plan(2, "openai")}, nil, map[string]bool{"openai": false, "mistral": true}},
		{"the only account, paid per use", []ToolAccount{{ID: 2, Provider: "openai", Type: "api"}}, nil, map[string]bool{"openai": true}},
		{"nothing read yet, or no more", []ToolAccount{plan(1, "anthropic"), plan(2, "google"), plan(3, "openai")}, nil,
			map[string]bool{"anthropic": false, "google": false, "openai": true}},
		{"only a stale reading", []ToolAccount{plan(1, "anthropic"), plan(3, "openai")},
			[]QuotaWindow{window(1, 100, -time.Hour)}, map[string]bool{"anthropic": false, "openai": true}},
		{"a connector that declares it reads it", []ToolAccount{plan(1, "anthropic"),
			{ID: 2, Provider: "openai", Type: "subscription", Capabilities: []byte(`{"present":{"agora/account.quota.read":{}}}`)}},
			nil, map[string]bool{"openai": false}},
		{"paid per use, nothing read", []ToolAccount{plan(1, "google"), {ID: 2, Provider: "anthropic", Type: "api"}}, nil,
			map[string]bool{"anthropic": true, "google": false}},
		{"full until its reset", []ToolAccount{plan(1, "anthropic"), plan(2, "openai")},
			[]QuotaWindow{window(2, 100, time.Hour)}, map[string]bool{"openai": false}},
		{"full, reset since", []ToolAccount{plan(1, "anthropic"), plan(2, "openai")},
			[]QuotaWindow{window(2, 100, -time.Hour)}, map[string]bool{"openai": true}},
		{"used, reset since", []ToolAccount{plan(1, "anthropic"), plan(2, "openai")},
			[]QuotaWindow{window(1, 60, -time.Hour)}, map[string]bool{"anthropic": false}},
	} {
		got := UnknownFillings(c.accounts, c.quotas, now)
		for prov, want := range c.unknown {
			if got[prov] != want {
				t.Errorf("%s: unknown[%s] = %v, want %v", c.name, prov, got[prov], want)
			}
		}
	}
}

func TestUnknownFillingIsNeverPickedByItself(t *testing.T) {
	models := []AvailableModel{
		{ID: "gpt-x", Rank: FastRank, Account: "openai", Tool: "codex"},
		{ID: "gpt-y", Rank: StandardRank, Account: "openai", Tool: "codex"},
	}
	arb := NewDefaultArbiter()
	arb.Unknown = map[string]bool{"openai": true}
	for _, rank := range AllLevelRanks {
		if c := arb.Choose(models, nil, rank, nil, nil); c != nil {
			t.Errorf("rank %d picked %s", rank, c.Model.ID)
		}
		if c := arb.Fallback(models, nil, rank, nil, nil); c != nil {
			t.Errorf("rank %d fell back on %s", rank, c.Model.ID)
		}
	}
	if got := arb.EvaluateLevelCandidates(models, nil, nil, FastRank, nil, false, nil); len(got) != 1 || got[0].Reason != "unknown_filling" || got[0].Eligible {
		t.Errorf("candidates = %+v", got)
	}
	if c := arb.ToolNamed().Choose(models, nil, StandardRank, nil, nil); c == nil || c.Model.ID != "gpt-y" {
		t.Errorf("a named tool must get its model, got %+v", c)
	}
}
