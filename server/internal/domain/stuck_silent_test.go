package domain

import (
	"testing"
	"time"
)

func TestEvaluateSilentUnanswered(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)
	onlineAt := now.Add(-2 * time.Minute)
	oldest := now.Add(-45 * time.Minute)
	nominal := SilentSessionInput{
		MachineLastSeenAt:  onlineAt,
		UnansweredCount:    3,
		OldestUnansweredAt: &oldest,
	}

	if waited, silent := EvaluateSilentUnanswered(nominal, now, DefaultSilentMaxMachineAge, DefaultSilentMinUnanswered, DefaultSilentMinWait); !silent || waited != 45*time.Minute {
		t.Fatalf("nominal case: waited=%v silent=%v, want 45m true", waited, silent)
	}

	cases := map[string]SilentSessionInput{
		"machine offline":    {UnansweredCount: 3, OldestUnansweredAt: &oldest, MachineLastSeenAt: now.Add(-6 * time.Minute)},
		"machine never seen": {UnansweredCount: 3, OldestUnansweredAt: &oldest},
		"delivery blocked":   {MachineLastSeenAt: onlineAt, DeliveryBlocked: true, UnansweredCount: 3, OldestUnansweredAt: &oldest},
		"in turn":            {MachineLastSeenAt: onlineAt, InTurn: true, UnansweredCount: 3, OldestUnansweredAt: &oldest},
		"single message":     {MachineLastSeenAt: onlineAt, UnansweredCount: 1, OldestUnansweredAt: &oldest},
		"no timestamp":       {MachineLastSeenAt: onlineAt, UnansweredCount: 3},
		"wait under 30m": {MachineLastSeenAt: onlineAt, UnansweredCount: 3,
			OldestUnansweredAt: ptrTime(now.Add(-29 * time.Minute))},
	}
	for name, input := range cases {
		if _, silent := EvaluateSilentUnanswered(input, now, DefaultSilentMaxMachineAge, DefaultSilentMinUnanswered, DefaultSilentMinWait); silent {
			t.Errorf("%s: expected not silent", name)
		}
	}
}

func ptrTime(v time.Time) *time.Time { return &v }
