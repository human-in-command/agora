package domain

import (
	"testing"
	"time"
)

func TestEvaluateMessageNotReceived(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	laggingSince := now.Add(-12 * time.Minute)
	nominal := MessageNotReceivedInput{
		LastSeenAt:   now.Add(-2 * time.Minute),
		LaggingSince: &laggingSince,
	}

	if lag, behind := EvaluateMessageNotReceived(nominal, now, DefaultNotReceivedMaxOnlineAge, DefaultNotReceivedMinLag); !behind || lag != 12*time.Minute {
		t.Fatalf("nominal: lag=%v behind=%v, want 12m true", lag, behind)
	}

	cases := map[string]MessageNotReceivedInput{
		"machine offline":    {LastSeenAt: now.Add(-6 * time.Minute), LaggingSince: &laggingSince},
		"no heartbeat":       {LaggingSince: &laggingSince},
		"no lagging message": {LastSeenAt: now.Add(-time.Minute)},
		"lag too short": func() MessageNotReceivedInput {
			recent := now.Add(-2 * time.Minute)
			return MessageNotReceivedInput{LastSeenAt: now.Add(-time.Minute), LaggingSince: &recent}
		}(),
	}
	for name, input := range cases {
		if _, behind := EvaluateMessageNotReceived(input, now, DefaultNotReceivedMaxOnlineAge, DefaultNotReceivedMinLag); behind {
			t.Errorf("%s: behind=true, want false", name)
		}
	}
}
