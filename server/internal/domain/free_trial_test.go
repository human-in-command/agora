package domain

import (
	"testing"
	"time"
)

func TestTrialOutcomeOf(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	over := now.Add(-time.Minute)
	pause := func(b AccountBackoff) []byte { return WriteAccountBackoff(nil, &b) }
	withTrial := func(caps []byte, until time.Time) []byte {
		return append(caps[:len(caps)-1], []byte(`,"trial":{"until":"`+until.Format(time.RFC3339Nano)+`"}}`)...)
	}

	cases := map[string]struct {
		caps []byte
		want TrialOutcome
	}{
		"no pause":                    {nil, TrialNotNeeded},
		"pause still running":         {pause(AccountBackoff{N: 1, Until: now.Add(time.Hour), Reason: "usage limit"}), TrialNotNeeded},
		"pause ended, time not given": {pause(AccountBackoff{N: 1, Until: over, Reason: "usage limit"}), TrialClaimable},
		"pause ended, time was given": {pause(AccountBackoff{N: 1, Until: over, Reason: "usage limit", Stated: true}), TrialNotNeeded},
		"another launch is trying it": {withTrial(pause(AccountBackoff{N: 1, Until: over, Reason: "usage limit"}), now.Add(5*time.Minute)), TrialHeldByOther},
		"the trial expired":           {withTrial(pause(AccountBackoff{N: 1, Until: over, Reason: "usage limit"}), now.Add(-time.Second)), TrialClaimable},
	}
	for name, c := range cases {
		if got := TrialOutcomeOf(c.caps, now); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestWritingThePauseEndsTheTrial(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	caps := []byte(`{"backoff":{"n":1,"until":"2026-12-18T09:00:00Z","reason":"usage limit"},"trial":{"until":"2026-12-18T10:05:00Z"}}`)
	if !TrialHeld(caps, now) {
		t.Fatal("setup: the trial must be held")
	}
	next := AdvanceAccountBackoff(ReadAccountBackoff(caps), "usage limit", now, nil)
	if TrialHeld(WriteAccountBackoff(caps, &next), now) {
		t.Fatal("a new failure must end the trial")
	}
	if TrialHeld(WriteAccountBackoff(caps, nil), now) {
		t.Fatal("a success must end the trial")
	}
}

func TestTrialHeldAccountIsPausedForOtherLaunches(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	caps := []byte(`{"backoff":{"n":1,"until":"2026-12-18T09:00:00Z","reason":"usage limit"},"trial":{"until":"2026-12-18T10:05:00Z"}}`)
	acc := ToolAccount{ID: 7, Provider: "grok", BillingTier: BillingTierFree, Capabilities: caps}
	if !QuotaPausedProviders([]ToolAccount{acc}, now)["grok"] {
		t.Fatal("the arbitration must see an account under trial as paused")
	}
	acc.Capabilities = []byte(`{"backoff":{"n":1,"until":"2026-12-18T09:00:00Z","reason":"usage limit"}}`)
	if QuotaPausedProviders([]ToolAccount{acc}, now)["grok"] {
		t.Fatal("an account whose pause ended and nobody tries is free to be tried")
	}
	// An explicit launch aimed at the account under trial is refused with account_exhausted.
	acc.Capabilities = caps
	if ref := CheckAccountNotExhausted(acc, "opencode", "x", nil, now); ref == nil || ref.Code != CodeAccountExhausted {
		t.Fatalf("want account_exhausted, got %v", ref)
	}
}
