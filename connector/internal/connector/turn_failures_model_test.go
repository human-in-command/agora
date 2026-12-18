package connector

import (
	"testing"
	"time"

	"agora/connector/internal/contract"
)

func TestGoneModelIsReportedAtOnce(t *testing.T) {
	var troubles turnTroubles
	now := time.Unix(1_000_000, 0)
	if troubles.due("opencode|a", contract.TurnResult{Key: "a", Cause: "connection lost"}, now) {
		t.Fatal("an ordinary failure waits for the next ones")
	}
	gone := "turn stopped: model does not exist: Not Found (HTTP 404)"
	if !troubles.due("opencode|b", contract.TurnResult{Key: "b", Cause: gone}, now) {
		t.Fatal("a gone model is said at once")
	}
}

func TestTurnCutByUsageLimitIsReportedAtOnce(t *testing.T) {
	var troubles turnTroubles
	now := time.Unix(1_000_000, 0)
	cut := "You've hit your limit · resets 5pm"
	if !troubles.due("claude|a", contract.TurnResult{Key: "a", Cause: cut}, now) {
		t.Fatal("a turn cut by a usage limit is said at once")
	}
	// A momentary rate limit is not a cut: it waits for the next failures.
	if troubles.due("claude|b", contract.TurnResult{Key: "b", Cause: "rate limit exceeded, retry later"}, now) {
		t.Fatal("a rate limit is not a usage limit")
	}
}
