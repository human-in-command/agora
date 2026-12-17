package domain

import (
	"testing"
	"time"
)

// at: a reading n minutes before now, to keep the table readable.
func at(now time.Time, minutes int) *time.Time {
	t := now.Add(-time.Duration(minutes) * time.Minute)
	return &t
}

func TestDecideSessionAnswer(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		in        SessionAnswerInput
		wantState string
		wantWhy   string
	}{
		{"a listening session answers", SessionAnswerInput{Now: now, State: "listening"}, "listening", ""},
		// A turn is never "will not answer" on its own: no capability says whether
		// a tool counts its usage during the turn or only at its end (#895), so a
		// long turn that measured nothing stays a turn.
		{"a long turn stays a turn",
			SessionAnswerInput{Now: now, State: "busy"}, "busy", ""},
		{"a suspended subscription wins over a running turn",
			SessionAnswerInput{Now: now, State: "busy", Suspended: true}, SessionStateWillNotAnswer, AnswerReasonSubscriptionSuspended},
		{"a suspended subscription wins over hibernation",
			SessionAnswerInput{Now: now, State: "hibernated", Suspended: true}, SessionStateWillNotAnswer, AnswerReasonSubscriptionSuspended},
		{"a hibernated session on a paused subscription",
			SessionAnswerInput{Now: now, State: "hibernated", CreditPaused: true}, SessionStateWillNotAnswer, AnswerReasonSubscriptionPaused},
		{"a hibernated session on a sound subscription stays hibernated",
			SessionAnswerInput{Now: now, State: "hibernated"}, "hibernated", ""},
		{"an exhausted subscription",
			SessionAnswerInput{Now: now, State: "listening", CreditPaused: true, CreditPausedUntil: at(now, -30)}, SessionStateWillNotAnswer, AnswerReasonSubscriptionPaused},
		{"a pause whose end is behind us answers, without waiting for the sweeper",
			SessionAnswerInput{Now: now, State: "listening", CreditPaused: true, CreditPausedUntil: at(now, 5)}, "listening", ""},
		{"an ended session keeps its state",
			SessionAnswerInput{Now: now, State: "ended", Suspended: true}, "ended", ""},
		{"an unreachable host stays the fact to show",
			SessionAnswerInput{Now: now, State: "unreachable", CreditPaused: true}, "unreachable", ""},
		{"a listening session answers",
			SessionAnswerInput{Now: now, State: "listening"}, "listening", ""},
	}
	for _, c := range cases {
		got := DecideSessionAnswer(c.in)
		if got.State != c.wantState || got.Reason != c.wantWhy {
			t.Errorf("%s: got %q/%q, want %q/%q", c.name, got.State, got.Reason, c.wantState, c.wantWhy)
		}
		if got.WillAnswer() != (c.wantState != SessionStateWillNotAnswer) {
			t.Errorf("%s: WillAnswer disagrees with the state %q", c.name, got.State)
		}
	}
	if got := DecideSessionAnswer(SessionAnswerInput{Now: now, State: "listening", CreditPaused: true, CreditPausedUntil: at(now, -30)}); got.Until == nil {
		t.Fatalf("a paused subscription carries until: %+v", got)
	}
	if got := DecideSessionAnswer(SessionAnswerInput{Now: now, State: "listening", CreditPaused: true}); got.Until != nil {
		t.Fatalf("a pause without a reading invents no end: %+v", got)
	}
}
