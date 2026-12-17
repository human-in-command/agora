package sqllisting

import (
	"strings"
	"testing"
)

// The two branches of the rule: a sleeping session proves an open, unarchived thread;
// any other session keeps the window its caller passed, verbatim.
func TestSessionListed(t *testing.T) {
	rule := SessionListed("h.state", "s.ended_at IS NULL")
	for _, want := range []string{
		"CASE WHEN h.state = 'hibernated'",
		"FROM thread_participants tp",
		"t.state = 'open'",
		"t.archived_at IS NULL",
		"ELSE s.ended_at IS NULL",
	} {
		if !strings.Contains(rule, want) {
			t.Fatalf("the rule does not carry %q: %s", want, rule)
		}
	}
	if other := SessionListed("hh.state", "x = 1"); !strings.Contains(other, "ELSE x = 1") {
		t.Fatalf("the caller's window must come back as it is, got %s", other)
	}
}
