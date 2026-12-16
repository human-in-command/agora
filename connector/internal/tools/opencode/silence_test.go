package opencode

import (
	"testing"
	"time"
)

func TestTurnSilent(t *testing.T) {
	if !turnSilent(0, turnSilenceMax) {
		t.Fatal("nothing written after the delay: the turn is stuck")
	}
	if turnSilent(0, turnSilenceMax-time.Second) || turnSilent(1, 5*time.Hour) {
		t.Fatal("a young turn, or one that wrote, is never cut")
	}
	r := ParseOutput(silentTurnEvent)
	if !r.RateLimited() || r.Err() == nil {
		t.Fatalf("the stop must read as an exhausted subscription: %+v", r)
	}
	if _, _, report := r.QuotaWindow(time.Now()); !report {
		t.Fatal("the subscription must be set aside")
	}
}
