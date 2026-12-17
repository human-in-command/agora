package app

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
)

func TestNormalizeQuotaWindowAndLegacyAlias(t *testing.T) {
	cases := map[string]string{
		"semaine": "week",
		"Semaine": "week",
		"jour":    "day",
		"mois":    "month",
		"5h":      "5h",
		"week":    "week",
		"cycle":   "cycle",
	}
	for in, want := range cases {
		if got := domain.NormalizeQuotaWindow(in); got != want {
			t.Errorf("NormalizeQuotaWindow(%q) = %q, want %q", in, got, want)
		}
	}
	if got := domain.LegacyQuotaWindowAlias("week"); got != "semaine" {
		t.Errorf("LegacyQuotaWindowAlias(week) = %q, want semaine", got)
	}
	if got := domain.LegacyQuotaWindowAlias("5h"); got != "" {
		t.Errorf("LegacyQuotaWindowAlias(5h) = %q, want empty", got)
	}
}

func TestSharedQuotaReadingCadenceAndSlots(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)

	// Anthropic stays at 30 min even when 5h >= 60%.
	high5h := 75.0
	low5h := 25.0
	if got := effectiveQuotaInterval("anthropic", &high5h); got != 30*time.Minute {
		t.Fatalf("anthropic interval = %v, want 30m", got)
	}
	if got := effectiveQuotaInterval("zai", &low5h); got != 15*time.Minute {
		t.Fatalf("zai low-5h interval = %v, want 15m", got)
	}
	if got := effectiveQuotaInterval("zai", &high5h); got != 5*time.Minute {
		t.Fatalf("zai high-5h interval = %v, want 5m", got)
	}

	// OpenRouter has only the UTC-day free counter (no 5h window to trigger
	// the fast path): it reads every 5 minutes whatever the 5h usage says.
	if got := effectiveQuotaInterval("openrouter", nil); got != 5*time.Minute {
		t.Fatalf("openrouter interval = %v, want 5m", got)
	}
	if got := effectiveQuotaInterval("OpenRouter", &low5h); got != 5*time.Minute {
		t.Fatalf("openrouter low-5h interval = %v, want 5m", got)
	}
	if got := nextQuotaReading(&t0, nil, "openrouter", nil); got == nil || !got.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("openrouter nextQuotaReading = %v, want %v", got, t0.Add(5*time.Minute))
	}

	// Never measured + no backoff => immediate reading (nil).
	if got := nextQuotaReading(nil, nil, "zai", nil); got != nil {
		t.Fatalf("never measured nextQuotaReading = %v, want nil", got)
	}

	// Deferred push 5 minutes after last measure must NOT advance next_read_at.
	slots := newQuotaReadSlots()
	allowed := nextQuotaReading(&t0, nil, "anthropic", nil)
	if allowed == nil || !allowed.Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("allowed = %v, want %v", allowed, t0.Add(30*time.Minute))
	}
	t5 := t0.Add(5 * time.Minute)
	got := slots.Next(42, "host-a", allowed, t5, false)
	if got == nil || !got.Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("deferred push at +5m returned %v, want original %v", got, t0.Add(30*time.Minute))
	}

	// Once past allowed (+31m), host-a probing receives allowed (past) and claims 2m slot.
	t31 := t0.Add(31 * time.Minute)
	gotA := slots.Next(42, "host-a", allowed, t31, true)
	if gotA == nil || !gotA.Equal(*allowed) {
		t.Fatalf("host-a probe at +31m returned %v, want %v", gotA, allowed)
	}

	// 10s later, host-b probing must wait until host-a's 2-minute slot expires.
	gotB := slots.Next(42, "host-b", allowed, t31.Add(10*time.Second), true)
	if gotB == nil || !gotB.Equal(t31.Add(2*time.Minute)) {
		t.Fatalf("host-b probe during slot returned %v, want %v", gotB, t31.Add(2*time.Minute))
	}

	// Releasing the slot lets host-b acquire it if still past allowed.
	slots.FreeUp(42)
	gotB2 := slots.Next(42, "host-b", allowed, t31.Add(15*time.Second), true)
	if gotB2 == nil || !gotB2.Equal(*allowed) {
		t.Fatalf("host-b probe after release returned %v, want %v", gotB2, allowed)
	}
}

func TestQuotaBackoff429ScheduleAndItsOwnKey(t *testing.T) {
	now := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)

	if !isQuotaRateLimitError("provider: too many requests (429)") {
		t.Fatal("expected 429 error to be recognized")
	}
	if isQuotaRateLimitError("temporary network timeout") {
		t.Fatal("unexpected 429 match for non-429 error")
	}
	if isQuotaRateLimited("unmeasured", "no public quota endpoint (exhaustion reported on 429)") {
		t.Fatal("a provider without a meter is not a refused reading")
	}
	if !isQuotaRateLimited("rate_limited", "paused") || !isQuotaRateLimited("", "provider: too many requests (429)") {
		t.Fatal("expected the code, or the text of a connector without codes, to be recognized")
	}

	b1 := advanceQuotaBackoff(nil, now)
	if b1.N != 1 || !b1.Until.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("b1 = %+v, want N=1 +10m", b1)
	}
	b2 := advanceQuotaBackoff(&b1, now)
	if b2.N != 2 || !b2.Until.Equal(now.Add(20*time.Minute)) {
		t.Fatalf("b2 = %+v, want N=2 +20m", b2)
	}
	b3 := advanceQuotaBackoff(&b2, now)
	if b3.N != 3 || !b3.Until.Equal(now.Add(40*time.Minute)) {
		t.Fatalf("b3 = %+v, want N=3 +40m", b3)
	}
	b4 := advanceQuotaBackoff(&b3, now)
	if b4.N != 4 || !b4.Until.Equal(now.Add(time.Hour)) {
		t.Fatalf("b4 = %+v, want N=4 +1h cap", b4)
	}

	// Writes its own key, round-trips, and leaves every other capability field
	// alone -- the account pause included (#942).
	accountPause := []byte(`{"plan":"pro","backoff":{"n":2,"until":"2026-12-02T13:20:00Z","reason":"quota"}}`)
	if parsed := readQuotaBackoff(accountPause); parsed != nil {
		t.Fatalf("a refusal pause is not a reading pause: %+v", parsed)
	}

	updated := writeQuotaBackoff(accountPause, &b3)
	var m map[string]any
	if err := json.Unmarshal(updated, &m); err != nil {
		t.Fatalf("unmarshal updated caps: %v", err)
	}
	if m["plan"] != "pro" {
		t.Fatalf("plan field lost after writeQuotaBackoff: %v", m)
	}
	if _, kept := m["backoff"]; !kept {
		t.Fatalf("writeQuotaBackoff dropped the account pause: %v", m)
	}
	if readQuotaBackoff(updated) == nil || readQuotaBackoff(updated).N != 3 {
		t.Fatalf("failed to round-trip the reading pause: %+v", readQuotaBackoff(updated))
	}

	cleared := writeQuotaBackoff(updated, nil)
	if readQuotaBackoff(cleared) != nil {
		t.Fatalf("expected cleared reading pause to be nil, got %+v", readQuotaBackoff(cleared))
	}
	var clearedDoc map[string]any
	if err := json.Unmarshal(cleared, &clearedDoc); err != nil {
		t.Fatalf("unmarshal cleared caps: %v", err)
	}
	if _, kept := clearedDoc["backoff"]; !kept {
		t.Fatalf("a successful reading cleared the account pause: %v", clearedDoc)
	}
}

// A refused reading (HTTP 429 on the usage endpoint) still slows the next
// reading down: the connector reads its next slot from the server, and the
// subscription stays available meanwhile (#942).
func TestRefusedReadingOnlyDelaysTheNextRead(t *testing.T) {
	now := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	caps := writeQuotaBackoff([]byte(`{"plan":"pro"}`), nil)
	st := advanceQuotaBackoff(readQuotaBackoff(caps), now)
	caps = writeQuotaBackoff(caps, &st)

	if pause := domain.ActiveAccountBackoff(caps, now); pause != nil {
		t.Fatalf("a refused reading must not pause the account, got %+v", pause)
	}
	read := readQuotaBackoff(caps)
	if read == nil || !read.Until.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("reading pause = %+v, want +10m", read)
	}
	// The last reading is 40 minutes old: the cadence alone would allow an
	// immediate reading, the pause holds it until it ends.
	measured := now.Add(-40 * time.Minute)
	until := read.Until
	next := nextQuotaReading(&measured, &until, "anthropic", nil)
	if next == nil || !next.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("next reading = %v, want the end of the pause %v", next, now.Add(10*time.Minute))
	}
}
