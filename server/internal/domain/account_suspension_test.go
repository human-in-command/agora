package domain

import (
	"errors"
	"testing"
)

// The flag is stored on every account of the suspended provider (#121).
func suspensionAccounts() []ToolAccount {
	return []ToolAccount{
		{ID: 1, Provider: "anthropic", Label: "Claude Max", Suspended: true},
		{ID: 2, Provider: "openai", Label: "ChatGPT Pro"},
		{ID: 3, Provider: "openai", Label: "ChatGPT Plus"},
		{ID: 4, Provider: "anthropic", Label: "Claude Team", Suspended: true},
	}
}

func TestSuspendedProvidersIsPerProvider(t *testing.T) {
	got := SuspendedProviders(suspensionAccounts())
	if !got["anthropic"] || got["openai"] || len(got) != 1 {
		t.Fatalf("want only anthropic suspended, got %v", got)
	}
	// One flagged account is enough: the provider is out of play.
	partial := []ToolAccount{{ID: 2, Provider: "openai"}, {ID: 3, Provider: "OpenAI", Suspended: true}}
	if !SuspendedProviders(partial)["openai"] {
		t.Fatal("a provider with a suspended account must be suspended")
	}
}

func TestWithoutSuspendedInstallations(t *testing.T) {
	one, two, four := int64(1), int64(2), int64(4)
	insts := []Installation{
		{ID: 10, Tool: "claude-code", ToolAccountID: &one},
		{ID: 11, Tool: "codex", ToolAccountID: &two},
		{ID: 12, Tool: "claude-code", ToolAccountID: &four},
		{ID: 13, Tool: "claude-code"}, // no account link: the tool's provider decides
		{ID: 14, Tool: "codex"},
	}
	got := WithoutSuspendedInstallations(insts, suspensionAccounts())
	if len(got) != 2 || got[0].ID != 11 || got[1].ID != 14 {
		t.Fatalf("want installations 11 and 14, got %+v", got)
	}
	if n := len(WithoutSuspendedInstallations(insts, nil)); n != len(insts) {
		t.Fatalf("nothing suspended: want %d installations, got %d", len(insts), n)
	}
}

func TestAllKnownInstallationsSuspended(t *testing.T) {
	one, two, four := int64(1), int64(2), int64(4)
	cases := []struct {
		name  string
		insts []Installation
		want  bool
	}{
		{"no installation", nil, false},
		{"a blank tool names nothing", []Installation{{ID: 1, Tool: "  "}}, false},
		{"linked to a suspended account", []Installation{{ID: 2, Tool: "claude-code", ToolAccountID: &one}}, true},
		{"the tool's provider is suspended", []Installation{{ID: 3, Tool: "claude-code"}}, true},
		{"one active installation", []Installation{{ID: 4, Tool: "codex", ToolAccountID: &two}}, false},
		{
			"every known installation suspended",
			[]Installation{
				{ID: 5, Tool: "claude-code", ToolAccountID: &one},
				{ID: 6, Tool: "claude-code", ToolAccountID: &four},
			},
			true,
		},
		{
			"one suspended and one active",
			[]Installation{
				{ID: 7, Tool: "claude-code", ToolAccountID: &one},
				{ID: 8, Tool: "codex", ToolAccountID: &two},
			},
			false,
		},
		{
			"a multi-account installation all suspended",
			[]Installation{{ID: 9, Tool: "opencode", Accounts: []InstallationAccount{{ToolAccountID: one}, {ToolAccountID: four}}}},
			true,
		},
		{
			"a multi-account installation partly active",
			[]Installation{{ID: 10, Tool: "opencode", Accounts: []InstallationAccount{{ToolAccountID: one}, {ToolAccountID: two}}}},
			false,
		},
		{"an unknown tool with no provider", []Installation{{ID: 11, Tool: "custom-cli"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AllKnownInstallationsSuspended(c.insts, suspensionAccounts()); got != c.want {
				t.Fatalf("AllKnownInstallationsSuspended = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCheckInstallationNotSuspended(t *testing.T) {
	accs := suspensionAccounts()
	one, two := int64(1), int64(2)
	ref := CheckInstallationNotSuspended(Installation{Tool: "claude-code", ToolAccountID: &one}, accs)
	if ref == nil {
		t.Fatal("suspended provider: want a refusal")
	}
	if ref.Code != CodeAccountSuspended || !errors.Is(ref, ErrConflict) {
		t.Fatalf("want a 409 account_suspended, got code=%s kind=%v", ref.Code, ref.Kind)
	}
	if ref.Why == "" || ref.WhatToDo == "" {
		t.Fatalf("refusal must carry why and what_to_do: %+v", ref)
	}
	if CheckInstallationNotSuspended(Installation{Tool: "codex", ToolAccountID: &two}, accs) != nil {
		t.Fatal("provider in play: want no refusal")
	}
}

func TestCheckToolNotSuspended(t *testing.T) {
	accs := suspensionAccounts()
	if ref := CheckToolNotSuspended("claude-code", nil, accs); ref == nil || ref.Code != CodeAccountSuspended {
		t.Fatalf("tool of a suspended provider: want account_suspended, got %+v", ref)
	}
	if ref := CheckToolNotSuspended("codex", nil, accs); ref != nil {
		t.Fatalf("codex: provider in play, got %+v", ref)
	}
	if ref := CheckToolNotSuspended("", nil, accs); ref != nil {
		t.Fatalf("no tool: nothing to judge, got %+v", ref)
	}
	// An installation linked to a suspended provider's account is refused even when
	// its tool name alone does not tell the provider.
	one := int64(1)
	insts := []Installation{{ID: 20, Tool: "custom-cli", ToolAccountID: &one}}
	if ref := CheckToolNotSuspended("custom-cli", insts, accs); ref == nil {
		t.Fatal("installation linked to a suspended account: want a refusal")
	}
}

func TestArbiterNeverPicksSuspendedProvider(t *testing.T) {
	models := []AvailableModel{
		{ID: "claude-opus", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"},
		{ID: "gpt-x", Rank: StandardRank, Account: "openai", Tool: "codex"},
	}
	a := NewDefaultArbiter()
	a.Suspended = map[string]bool{"anthropic": true}
	for _, m := range a.Category(models, StandardRank, nil) {
		if m.Account == "anthropic" {
			t.Fatalf("suspended provider must not be a candidate: %+v", m)
		}
	}
	a.Suspended = map[string]bool{"anthropic": true, "openai": true}
	if c := a.Choose(models, nil, StandardRank, nil); c != nil {
		t.Fatalf("every provider suspended: want no choice, got %+v", c)
	}
	if fb := a.Fallback(models, nil, BasicRank, nil); fb != nil {
		t.Fatalf("every provider suspended: want no fallback, got %+v", fb)
	}
}

func TestEvaluateLevelCandidatesReportsSuspendedBeforeManualOnly(t *testing.T) {
	catalog := []AvailableModel{{ID: "gpt-x", Rank: StandardRank, Account: "openai", Tool: "codex"}}
	a := NewDefaultArbiter()
	a.Suspended = map[string]bool{"openai": true}
	a.ManualOnly = map[string]bool{"openai": true}
	got := a.EvaluateLevelCandidates(catalog, nil, nil, nil, StandardRank, nil, nil)
	if len(got) != 1 || got[0].Reason != "suspended" || got[0].Eligible {
		t.Fatalf("want one ineligible candidate with reason suspended, got %+v", got)
	}
}
