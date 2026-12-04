package providers

import (
	"testing"
	"time"
)

// The back-off on 429 from Anthropic's usage API. Pure logic: the clock is
// given, no network.

func TestBackoffDelay(t *testing.T) {
	min := time.Minute
	cases := []struct {
		n          int
		retryAfter time.Duration
		expected   time.Duration
	}{
		{1, 0, 10 * min}, {2, 0, 20 * min}, {3, 0, 40 * min}, // without Retry-After: 10, 20, 40 min
		{4, 0, 60 * min}, {9, 0, 60 * min}, {200, 0, 60 * min}, // capped at 1 h, without overflow
		{1, 90 * time.Second, 90 * time.Second}, // Retry-After is authoritative, even when short
		{3, 25 * min, 25 * min},                 // … whatever the rank
		{1, 5 * time.Hour, 60 * min},            // … but the cap holds
	}
	for _, c := range cases {
		if got := BackoffDelay(c.n, c.retryAfter); got != c.expected {
			t.Errorf("DelaiRecul(%d, %v) = %v, attendu %v", c.n, c.retryAfter, got, c.expected)
		}
	}
}

func TestReadRetryAfter(t *testing.T) {
	now := time.Date(2026, 10, 7, 18, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"120": 120 * time.Second, " 30 ": 30 * time.Second,
		"Wed, 07 Oct 2026 18:10:00 GMT": 10 * time.Minute,
		"Wed, 07 Oct 2026 17:00:00 GMT": 0, // past date: nothing
		"":                              0, "abc": 0, "-5": 0,
	}
	for v, expected := range cases {
		if got := ReadRetryAfter(v, now); got != expected {
			t.Errorf("LireRetryAfter(%q) = %v, attendu %v", v, got, expected)
		}
	}
}

func TestBackoffCycle(t *testing.T) {
	var r Backoff
	t0 := time.Date(2026, 10, 7, 18, 13, 0, 0, time.UTC)
	if r.Waiting(t0) != 0 {
		t.Fatal("neuf : aucun recul")
	}
	r.Failure429(t0, 0) // 1st 429: 10 min
	if got := r.Waiting(t0.Add(5 * time.Minute)); got != 5*time.Minute {
		t.Errorf("5 min après : reste %v, attendu 5 min (pas d'appel à +5 min)", got)
	}
	if r.Waiting(t0.Add(10*time.Minute)) != 0 {
		t.Error("à +10 min : l'appel est permis")
	}
	t1 := t0.Add(10 * time.Minute)
	r.Failure429(t1, 0) // 2nd 429: 20 min
	if got := r.Waiting(t1.Add(time.Minute)); got != 19*time.Minute {
		t.Errorf("2e 429 : reste %v, attendu 19 min", got)
	}
	r.Success() // back to the normal pace
	if r.Waiting(t1.Add(time.Minute)) != 0 {
		t.Error("après un succès : plus de recul")
	}
	r.Failure429(t1, 0)
	if got := r.Waiting(t1); got != 10*time.Minute {
		t.Errorf("après succès, le rang repart de 1 : %v", got)
	}
	r.Failure429(t1, 45*time.Minute) // Retry-After provided
	if got := r.Waiting(t1); got != 45*time.Minute {
		t.Errorf("Retry-After : %v", got)
	}
}
