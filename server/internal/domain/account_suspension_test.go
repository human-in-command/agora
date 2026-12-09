package domain

import (
	"errors"
	"testing"
)

func suspensionAccounts() []ToolAccount {
	return []ToolAccount{
		{ID: 1, Provider: "anthropic", Label: "Claude Max", Suspended: true},
		{ID: 2, Provider: "openai", Label: "ChatGPT Pro"},
		{ID: 3, Provider: "openai", Label: "ChatGPT Plus", Suspended: true},
	}
}

func TestSuspendedProvidersOnlyWhenEveryAccountIsSuspended(t *testing.T) {
	got := SuspendedProviders(suspensionAccounts())
	if !got["anthropic"] {
		t.Fatalf("anthropic has its only account suspended: want suspended, got %v", got)
	}
	if got["openai"] {
		t.Fatalf("openai still has an account in play: want not suspended, got %v", got)
	}
}

func TestWithoutSuspendedInstallations(t *testing.T) {
	one, two, three := int64(1), int64(2), int64(3)
	insts := []Installation{
		{ID: 10, Tool: "claude-code", ToolAccountID: &one},
		{ID: 11, Tool: "codex", ToolAccountID: &two},
		{ID: 12, Tool: "codex", ToolAccountID: &three},
		{ID: 13, Tool: "opencode"},
	}
	got := WithoutSuspendedInstallations(insts, suspensionAccounts())
	if len(got) != 2 || got[0].ID != 11 || got[1].ID != 13 {
		t.Fatalf("want installations 11 and 13, got %+v", got)
	}
	if n := len(WithoutSuspendedInstallations(insts, nil)); n != len(insts) {
		t.Fatalf("no account suspended: want %d installations, got %d", len(insts), n)
	}
}

func TestCheckAccountNotSuspended(t *testing.T) {
	accs := suspensionAccounts()
	one, two := int64(1), int64(2)
	ref := CheckAccountNotSuspended(&one, accs, "claude-code")
	if ref == nil {
		t.Fatal("suspended account: want a refusal")
	}
	if ref.Code != CodeAccountSuspended || !errors.Is(ref, ErrConflict) {
		t.Fatalf("want a 409 account_suspended, got code=%s kind=%v", ref.Code, ref.Kind)
	}
	if ref.Why == "" || ref.WhatToDo == "" {
		t.Fatalf("refusal must carry why and what_to_do: %+v", ref)
	}
	if CheckAccountNotSuspended(&two, accs, "codex") != nil {
		t.Fatal("account in play: want no refusal")
	}
	if CheckAccountNotSuspended(nil, accs, "codex") != nil {
		t.Fatal("installation without account: want no refusal")
	}
}

func TestCheckToolNotSuspended(t *testing.T) {
	accs := suspensionAccounts()
	one, two, three := int64(1), int64(2), int64(3)
	insts := []Installation{
		{ID: 10, Tool: "claude-code", ToolAccountID: &one},
		{ID: 11, Tool: "codex", ToolAccountID: &three},
	}
	if ref := CheckToolNotSuspended("claude-code", insts, accs); ref == nil || ref.Code != CodeAccountSuspended {
		t.Fatalf("tool served only by a suspended account: want account_suspended, got %+v", ref)
	}
	if ref := CheckToolNotSuspended("codex", insts, accs); ref == nil {
		t.Fatal("codex served only by suspended account 3: want a refusal")
	}
	insts = append(insts, Installation{ID: 12, Tool: "codex", ToolAccountID: &two})
	if ref := CheckToolNotSuspended("codex", insts, accs); ref != nil {
		t.Fatalf("codex still served by account 2: want no refusal, got %+v", ref)
	}
	if ref := CheckToolNotSuspended("opencode", insts, accs); ref != nil {
		t.Fatalf("tool not installed: not this rule's concern, got %+v", ref)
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
	if c := a.Choose(models, nil, StandardRank, nil, nil); c != nil {
		t.Fatalf("every provider suspended: want no choice, got %+v", c)
	}
	if fb := a.Fallback(models, nil, FastRank, nil, nil); fb != nil {
		t.Fatalf("every provider suspended: want no fallback, got %+v", fb)
	}
}

func TestEvaluateLevelCandidatesReportsSuspendedBeforeManualOnly(t *testing.T) {
	catalog := []AvailableModel{{ID: "gpt-x", Rank: StandardRank, Account: "openai", Tool: "codex"}}
	a := NewDefaultArbiter()
	a.Suspended = map[string]bool{"openai": true}
	a.ManualOnly = map[string]bool{"openai": true}
	got := a.EvaluateLevelCandidates(catalog, nil, nil, StandardRank, nil, false, nil)
	if len(got) != 1 || got[0].Reason != "suspended" || got[0].Eligible {
		t.Fatalf("want one ineligible candidate with reason suspended, got %+v", got)
	}
}
