package domain

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestAdvanceAccountBackoffScheduleAndReset(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	b1 := AdvanceAccountBackoff(nil, "HTTP 503 Service Unavailable", now, nil)
	if b1.N != 1 || !b1.Until.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("b1 = %+v, want n=1 +10m", b1)
	}
	b2 := AdvanceAccountBackoff(&b1, "HTTP 503", b1.Until.Add(time.Minute), nil)
	if b2.N != 2 || !b2.Until.Equal(b1.Until.Add(21*time.Minute)) {
		t.Fatalf("b2 = %+v, want n=2 +20m", b2)
	}
	b3 := AdvanceAccountBackoff(&b2, "HTTP 429", b2.Until.Add(time.Minute), nil)
	if b3.N != 3 || b3.Until.Sub(b2.Until.Add(time.Minute)) != 40*time.Minute {
		t.Fatalf("b3 = %+v, want n=3 +40m", b3)
	}
	b4 := AdvanceAccountBackoff(&b3, "HTTP 429", b3.Until.Add(time.Minute), nil)
	if b4.N != 4 || b4.Until.Sub(b3.Until.Add(time.Minute)) != time.Hour {
		t.Fatalf("b4 = %+v, want n=4 +1h cap", b4)
	}

	// After AccountBackoffResetWindow without failure, counter resets to 1.
	bReset := AdvanceAccountBackoff(&b4, "HTTP 503", b4.Until.Add(AccountBackoffResetWindow+time.Minute), nil)
	if bReset.N != 1 {
		t.Fatalf("expected counter reset after quiet window, got %+v", bReset)
	}

	// Official resets_at later than delay wins.
	midnight := now.Add(6 * time.Hour)
	bOfficial := AdvanceAccountBackoff(nil, "daily limit", now, &midnight)
	if !bOfficial.Until.Equal(midnight) {
		t.Fatalf("expected official minUntil %v, got %v", midnight, bOfficial.Until)
	}
}

func TestAccountBackoffCapabilitiesRoundTripAndActiveCheck(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	baseCaps := []byte(`{"plan":"free","provider_label":"OpenCode Zen"}`)
	st := AdvanceAccountBackoff(nil, "HTTP 503", now, nil)

	updated := WriteAccountBackoff(baseCaps, &st)
	var m map[string]any
	if err := json.Unmarshal(updated, &m); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if m["plan"] != "free" || m["provider_label"] != "OpenCode Zen" {
		t.Fatalf("unrelated keys clobbered: %+v", m)
	}
	if active := ActiveAccountBackoff(updated, now.Add(5*time.Minute)); active == nil || active.N != 1 || active.Reason != "HTTP 503" {
		t.Fatalf("expected active backoff at +5m, got %+v", active)
	}
	if active := ActiveAccountBackoff(updated, now.Add(15*time.Minute)); active != nil {
		t.Fatalf("expected expired backoff at +15m, got %+v", active)
	}
	// Integrates seamlessly with existing QuotaPausedProviders.
	paused := QuotaPausedProviders([]ToolAccount{
		{ID: 1, Provider: "opencode", BillingTier: BillingTierFree, Capabilities: updated},
	}, now.Add(5*time.Minute))
	if !paused["opencode"] {
		t.Fatalf("expected QuotaPausedProviders to pause opencode during active backoff")
	}

	cleared := WriteAccountBackoff(updated, nil)
	if ReadAccountBackoff(cleared) != nil {
		t.Fatalf("expected backoff cleared, got %s", string(cleared))
	}
}

// The pause between two meter readings lives in its own capabilities key: no
// account reader mistakes it for a refusal (#942).
func TestReadBackoffStaysOutOfTheAccountPause(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	// What the app layer writes after a 429 on the usage endpoint.
	caps := []byte(`{"plan":"pro","read_backoff":{"n":1,"until":"2026-12-14T10:10:00Z"}}`)

	if st := ReadAccountBackoff(caps); st != nil {
		t.Fatalf("a refused reading is not an account refusal, got %+v", st)
	}
	if st := ActiveAccountBackoff(caps, now.Add(time.Minute)); st != nil {
		t.Fatalf("a refused reading must not pause the account, got %+v", st)
	}
	if paused := QuotaPausedProviders([]ToolAccount{
		{ID: 1, Provider: "opencode", BillingTier: BillingTierFree, Capabilities: caps},
	}, now.Add(time.Minute)); paused["opencode"] {
		t.Fatal("a refused reading must not take the provider out of automatic arbitration")
	}
	if windows := BackoffQuotaWindows([]ToolAccount{
		{ID: 1, Provider: "opencode", BillingTier: BillingTierFree, Capabilities: caps},
	}, now.Add(time.Minute)); len(windows) != 0 {
		t.Fatalf("a refused reading must not read as an exhausted window, got %+v", windows)
	}

	// A refusal to write the account pause leaves the reading pause alone.
	refused := AdvanceAccountBackoff(nil, "usage limit reached", now, nil)
	written := WriteAccountBackoff(caps, &refused)
	if !bytes.Contains(written, []byte(`"read_backoff"`)) {
		t.Fatalf("WriteAccountBackoff dropped the reading pause: %s", string(written))
	}
	cleared := WriteAccountBackoff(caps, nil)
	if !bytes.Contains(cleared, []byte(`"read_backoff"`)) {
		t.Fatalf("clearing the account pause dropped the reading pause: %s", string(cleared))
	}
}

func TestIsFreeFailureTriggeringBackoff(t *testing.T) {
	t.Parallel()
	for _, msg := range []string{
		"HTTP 503 Service Unavailable",
		"APIError (429) Rate limit exceeded: free-models-per-day",
		"usage limit reached for grok",
		"Free usage limit reached. Subscribe to keep going",
		"Rate limit exceeded: free-models-per-day-high-balance",
		"model overloaded, please retry",
		"Requesty: limit of concurrent requests reached, please retry",
		"opencode: Not Found: The requested model does not exist (HTTP 404)",
	} {
		if !IsFreeFailureTriggeringBackoff(msg) {
			t.Fatalf("expected %q to trigger free backoff", msg)
		}
	}
	for _, msg := range []string{"Provider returned error (HTTP 429)", "too many requests", "", "binary not found in PATH", "permission denied on workspace", "folder does not exist"} {
		if IsFreeFailureTriggeringBackoff(msg) {
			t.Fatalf("expected %q NOT to trigger free backoff", msg)
		}
	}
}
