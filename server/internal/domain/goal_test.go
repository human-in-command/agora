package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGoalIsStale(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	threeDaysAgo := now.Add(-3 * 24 * time.Hour)
	almostThreeDaysAgo := threeDaysAgo.Add(time.Second)
	fiveDaysAgo := now.Add(-5 * 24 * time.Hour)

	cases := []struct {
		name       string
		goal       string
		reviewedAt *time.Time
		msgsSince  int
		want       bool
	}{
		{"empty goal never stale", "", &fiveDaysAgo, 100, false},
		{"whitespace goal never stale", "   ", &fiveDaysAgo, 100, false},
		{"nil reviewedAt never stale", "Ship v1", nil, 100, false},
		{"under 3 days with many messages", "Ship v1", &almostThreeDaysAgo, 60, false},
		{"over 3 days with 39 messages", "Ship v1", &fiveDaysAgo, 39, false},
		{"exact 3 days and 40 messages", "Ship v1", &threeDaysAgo, 40, true},
		{"over 3 days and over 40 messages", "Ship v1", &fiveDaysAgo, 55, true},
		{"just reviewed with 0 messages", "Ship v1", &now, 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := GoalIsStale(tc.goal, tc.reviewedAt, tc.msgsSince, now)
			if got != tc.want {
				t.Fatalf("GoalIsStale(%q, %v, %d, now) = %v, want %v", tc.goal, tc.reviewedAt, tc.msgsSince, got, tc.want)
			}
		})
	}
}

func TestGoalReviewedAtAndShortDate(t *testing.T) {
	t.Parallel()
	created := time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)
	reviewed := time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC)

	if got := GoalReviewedAt("", &reviewed, created); got != nil {
		t.Fatalf("empty goal should return nil reviewedAt, got %v", got)
	}
	if got := GoalReviewedAt("Deliver v1", &reviewed, created); got == nil || !got.Equal(reviewed) {
		t.Fatalf("expected explicit reviewedAt %v, got %v", reviewed, got)
	}
	if got := GoalReviewedAt("Deliver v1", nil, created); got == nil || !got.Equal(created) {
		t.Fatalf("expected fallback to createdAt %v, got %v", created, got)
	}
	if got := GoalShortDate(&reviewed); got != "05/12" {
		t.Fatalf("GoalShortDate = %q, want 05/12", got)
	}
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	if got := WelcomeGoalShortDate(&reviewed, nil); got == nil || *got != "05/12" {
		t.Fatalf("WelcomeGoalShortDate (UTC) = %v, want 05/12", got)
	}
	if got := WelcomeGoalShortDate(&reviewed, paris); got == nil || *got != "06/12" {
		t.Fatalf("WelcomeGoalShortDate (Paris TZ) = %v, want 06/12", got)
	}
	if got := GoalShortDate(nil); got != "" {
		t.Fatalf("GoalShortDate(nil) = %q, want empty", got)
	}
}

func TestDecideGoalUpdate(t *testing.T) {
	t.Parallel()

	t.Run("sets initial goal", func(t *testing.T) {
		d, err := DecideGoalUpdate(42, "", "  Ship v1 cleanly  ", false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.TargetGoal != "Ship v1 cleanly" || d.OldGoal != "" || d.Confirmed {
			t.Fatalf("unexpected decision: %+v", d)
		}
	})

	t.Run("replaces existing goal with new text", func(t *testing.T) {
		d, err := DecideGoalUpdate(42, "Ship v1", "Ship v2", false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.TargetGoal != "Ship v2" || d.OldGoal != "Ship v1" || d.Confirmed {
			t.Fatalf("unexpected decision: %+v", d)
		}
	})

	t.Run("resubmitting unchanged goal counts as confirmation", func(t *testing.T) {
		d, err := DecideGoalUpdate(42, "Ship v1", "  Ship v1  ", false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !d.Confirmed || d.TargetGoal != "Ship v1" || d.OldGoal != "Ship v1" {
			t.Fatalf("expected confirmation, got %+v", d)
		}
	})

	t.Run("confirmOnly confirms existing goal", func(t *testing.T) {
		d, err := DecideGoalUpdate(42, "Ship v1", "", true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !d.Confirmed || d.TargetGoal != "Ship v1" {
			t.Fatalf("expected confirmation, got %+v", d)
		}
	})

	t.Run("confirmOnly without goal returns 409 no_goal", func(t *testing.T) {
		_, err := DecideGoalUpdate(42, "   ", "", true)
		var ref *Refusal
		if !errors.As(err, &ref) || ref.Code != CodeNoGoal {
			t.Fatalf("expected no_goal refusal, got %v", err)
		}
	})

	t.Run("rejects empty, multiline, or >300 rune goal", func(t *testing.T) {
		for _, bad := range []string{"", "   ", "line1\nline2", strings.Repeat("a", 301)} {
			if _, err := DecideGoalUpdate(42, "Ship v1", bad, false); err == nil {
				t.Fatalf("expected validation error for %q", bad)
			}
		}
	})
}
