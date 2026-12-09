package domain

import (
	"testing"
	"time"
)

// #136: the deck's last review dates the current round only if it follows its delivery.
func TestReviewOfRound(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	before, after := t0.Add(-time.Minute), t0.Add(time.Minute)
	if got := ReviewOfRound(&t0, &before); got != nil {
		t.Errorf("a review older than the delivery must not date the round, got %v", got)
	}
	if got := ReviewOfRound(&t0, &after); got == nil || !got.Equal(after) {
		t.Errorf("a review after the delivery dates the round, got %v", got)
	}
	if got := ReviewOfRound(nil, &after); got == nil {
		t.Errorf("without a delivery date, the review stands")
	}
	if got := ReviewOfRound(&t0, nil); got != nil {
		t.Errorf("no review, no date, got %v", got)
	}
}
