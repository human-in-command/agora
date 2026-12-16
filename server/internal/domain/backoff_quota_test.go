package domain

import (
	"strings"
	"testing"
	"time"
)

func TestBackoffQuotaWindows(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	account := func(until time.Time, reason ...string) ToolAccount {
		return ToolAccount{ID: 7, Provider: "opencode", Type: "subscription", BillingTier: BillingTierFree,
			Capabilities: WriteAccountBackoff(nil, &AccountBackoff{N: 1, Until: until,
				Reason: strings.Join(append(reason, "usage limit reached"), "")})}
	}
	scopes := []string{""}
	gone := account(now.Add(30 * time.Minute))
	gone.Capabilities = WriteAccountBackoff(nil, &AccountBackoff{N: 1, Until: now.Add(time.Hour), Reason: "model does not exist (HTTP 404)"})
	if got := BackoffQuotaWindows([]ToolAccount{gone}, now); len(got) != 0 {
		t.Fatalf("a gone model does not exhaust its account: %+v", got)
	}

	paused := BackoffQuotaWindows([]ToolAccount{account(now.Add(30 * time.Minute))}, now)
	if len(paused) != 1 || CreditExhausted(paused, scopes, now) == nil || CreditHasRoom(paused, scopes, now) {
		t.Fatalf("a paused account is exhausted and no target: %+v", paused)
	}
	over := BackoffQuotaWindows([]ToolAccount{account(now.Add(-10 * time.Minute))}, now)
	if CreditExhausted(over, scopes, now) != nil || CreditResetDueForWakeWindow(over, scopes, now) == nil {
		t.Fatalf("a pause just over wakes and no longer blocks: %+v", over)
	}
	if got := BackoffQuotaWindows([]ToolAccount{account(now.Add(-AccountBackoffResetWindow))}, now); len(got) != 0 {
		t.Fatalf("an old pause says nothing: %+v", got)
	}
}
