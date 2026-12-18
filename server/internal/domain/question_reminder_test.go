package domain

import (
	"testing"
	"time"
)

func TestReminderDelayDuration(t *testing.T) {
	for key, want := range map[string]time.Duration{"1h": time.Hour, "1d": 24 * time.Hour, "1w": 168 * time.Hour} {
		if got, ok := ReminderDelayDuration(key); !ok || got != want {
			t.Fatalf("%s: got %v %v", key, got, ok)
		}
	}
	if _, ok := ReminderDelayDuration("2h"); ok {
		t.Fatal("2h must be refused")
	}
}

func TestReminderRankAt(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Minute), now.Add(time.Minute)
	if ReminderRankAt(nil, now) != ReminderRankNormal {
		t.Fatal("nil must be normal")
	}
	if ReminderRankAt(&future, now) != ReminderRankHidden {
		t.Fatal("future must be hidden")
	}
	if ReminderRankAt(&past, now) != ReminderRankTop || ReminderRankAt(&now, now) != ReminderRankTop {
		t.Fatal("past or equal must be top")
	}
}
