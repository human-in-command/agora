package turnspine

import (
	"testing"
	"time"
)

// The turn's process gets a closed stdin: Stdin stays nil, so the child reads
// the null device — `opencode run` waits forever when its stdin stays open.
func TestNewCommandClosesStdin(t *testing.T) {
	t.Parallel()
	c := newCommand([]string{"tool", "run"}, "/repo", []string{"A=B"})
	if c.Stdin != nil {
		t.Fatalf("turn stdin must be closed (nil), got %T", c.Stdin)
	}
	if c.Dir != "/repo" || len(c.Env) != 1 || c.Env[0] != "A=B" {
		t.Fatalf("command = %+v", c)
	}
}

// backoff: the table — transient with a requested delay is capped at 5m,
// transient alone doubles from 5s up to 10m, a requested delay on any other
// failure is honored exactly (no ceiling: the provider asked for it), and
// the ordinary failure doubles from 30s up to 10m.
func TestBackoff(t *testing.T) {
	t.Parallel()
	cases := []struct {
		failures   int
		retryAfter time.Duration
		transient  bool
		want       time.Duration
	}{
		{1, 0, true, 5 * time.Second},
		{3, 0, true, 20 * time.Second},
		{8, 0, true, 10 * time.Minute}, // 5s<<7 = 640s, capped
		{1, 90 * time.Second, true, 90 * time.Second},
		{1, time.Hour, true, 5 * time.Minute},      // transient requested delay capped at 5m
		{1, 3 * time.Hour, false, 3 * time.Hour},   // requested delay honored as asked
		{1, 48 * time.Hour, false, 24 * time.Hour}, // a wrong header cannot sleep the session forever
		{1, 0, false, 30 * time.Second},
		{3, 0, false, 2 * time.Minute},
		{9, 0, false, 10 * time.Minute}, // 30s<<5 = 16m, capped
	}
	for _, c := range cases {
		if got := backoff(c.failures, c.retryAfter, c.transient); got != c.want {
			t.Fatalf("backoff(%d, %s, %v) = %s, want %s", c.failures, c.retryAfter, c.transient, got, c.want)
		}
	}
}
