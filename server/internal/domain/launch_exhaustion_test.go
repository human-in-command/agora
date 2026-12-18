package domain

import (
	"strings"
	"testing"
	"time"
)

func TestCheckAccountNotExhausted(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	full, room := 100.0, 80.0
	resets := now.Add(2 * time.Hour)
	past := now.Add(-time.Minute)
	stale := now.Add(-2 * time.Hour)

	acc := ToolAccount{ID: 7, OwnerUserID: 1, Provider: "anthropic", Label: "Anthropic Pro", Type: AccountTypeSubscription, BillingTier: BillingTierPaid}
	freeAcc := ToolAccount{ID: 9, OwnerUserID: 1, Provider: "opencode", Type: AccountTypeSubscription, BillingTier: BillingTierFree}

	window := func(scope string, util float64, measured, reset time.Time) QuotaWindow {
		return QuotaWindow{ToolAccountID: acc.ID, Scope: scope, WindowName: "week", Utilization: &util, MeasuredAt: measured, ResetsAt: &reset}
	}
	pausedCaps := WriteAccountBackoff(nil, &AccountBackoff{N: 1, Until: now.Add(30 * time.Minute), Reason: "usage limit reached"})
	goneCaps := WriteAccountBackoff(nil, &AccountBackoff{N: 1, Until: now.Add(time.Hour), Reason: "model does not exist (HTTP 404)"})

	cases := []struct {
		name    string
		acc     ToolAccount
		tool    string
		model   string
		windows []QuotaWindow
		blocked bool
	}{
		{
			name:    "a fresh window at the wall blocks",
			acc:     acc,
			tool:    "claude-code",
			model:   "claude-sonnet-5-5",
			windows: []QuotaWindow{window("", full, now, resets)},
			blocked: true,
		},
		{
			name:    "room is accepted",
			acc:     acc,
			tool:    "claude-code",
			model:   "claude-sonnet-5-5",
			windows: []QuotaWindow{window("", room, now, resets)},
		},
		{
			name:  "no measure is accepted (unknown quota does not block)",
			acc:   acc,
			tool:  "claude-code",
			model: "claude-sonnet-5-5",
		},
		{
			name:    "a window whose reset has passed is accepted",
			acc:     acc,
			tool:    "claude-code",
			model:   "claude-sonnet-5-5",
			windows: []QuotaWindow{window("", full, now, past)},
		},
		{
			name:    "a stale measure is accepted",
			acc:     acc,
			tool:    "claude-code",
			model:   "claude-sonnet-5-5",
			windows: []QuotaWindow{window("", full, stale, resets)},
		},
		{
			name:    "another scope full, the model's own scope with room is accepted",
			acc:     acc,
			tool:    "claude-code",
			model:   "claude-sonnet-5-5",
			windows: []QuotaWindow{window("opus", full, now, resets), window("sonnet", room, now, resets)},
		},
		{
			name:    "another scope full and the account-wide scope at the wall blocks",
			acc:     acc,
			tool:    "claude-code",
			model:   "claude-sonnet-5-5",
			windows: []QuotaWindow{window("opus", full, now, resets), window("", full, now, resets)},
			blocked: true,
		},
		{
			name:    "a free-tier account paused for quota blocks",
			acc:     withCaps(freeAcc, pausedCaps),
			tool:    "opencode",
			model:   "opencode/zen-free",
			blocked: true,
		},
		{
			name:  "a free-tier account paused for another cause is accepted",
			acc:   withCaps(freeAcc, goneCaps),
			tool:  "opencode",
			model: "opencode/zen-free",
		},
		{
			name:  "no account (local tool) is accepted",
			acc:   ToolAccount{ID: 0, Provider: "localbox"},
			tool:  "opencode",
			model: "localbox/qwen-35b",
		},
	}

	for _, tc := range cases {
		ref := CheckAccountNotExhausted(tc.acc, tc.tool, tc.model, tc.windows, now)
		if tc.blocked && ref == nil {
			t.Errorf("%s: expected a refusal, got nil", tc.name)
		}
		if !tc.blocked && ref != nil {
			t.Errorf("%s: expected acceptance, got %v", tc.name, ref)
		}
	}
}

func withCaps(acc ToolAccount, caps []byte) ToolAccount {
	acc.Capabilities = caps
	return acc
}

func TestExhaustedRefusalCarriesResetInTextAndDetails(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	full := 100.0
	resets := now.Add(2 * time.Hour)
	acc := ToolAccount{ID: 7, Provider: "anthropic", Label: "Anthropic Pro"}
	w := QuotaWindow{ToolAccountID: acc.ID, Scope: "", WindowName: "week", Utilization: &full, MeasuredAt: now, ResetsAt: &resets}

	ref := CheckAccountNotExhausted(acc, "claude-code", "claude-sonnet-5-5", []QuotaWindow{w}, now)
	if ref == nil {
		t.Fatal("expected a refusal")
	}
	if ref.Code != CodeAccountExhausted || ref.HTTPStatus() != 409 {
		t.Fatalf("got code=%s status=%d, want account_exhausted/409", ref.Code, ref.HTTPStatus())
	}
	if !strings.Contains(ref.Why, "2026-01-01 14:00 UTC") {
		t.Fatalf("why must carry the reset in UTC, got %q", ref.Why)
	}
	if ref.Details["resets_at"] != "2026-01-01T14:00:00Z" {
		t.Fatalf("details.resets_at = %v, want 2026-01-01T14:00:00Z", ref.Details["resets_at"])
	}
	// The interface writes its sentence from the label and tool as data (#1039).
	if ref.Details["label"] != "Anthropic Pro" || ref.Details["tool"] != "claude-code" {
		t.Fatalf("details label/tool = %v/%v, want Anthropic Pro/claude-code", ref.Details["label"], ref.Details["tool"])
	}
	if !strings.Contains(ref.WhatToDo, "--confirm-exhausted") {
		t.Fatalf("what_to_do must name the flag, got %q", ref.WhatToDo)
	}
}
