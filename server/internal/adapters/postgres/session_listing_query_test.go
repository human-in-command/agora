package postgres

import (
	"strings"
	"testing"
)

// TestSessionListingQueriesAreConcatenated reads the text of the two queries that
// list sessions and refuses the shape that broke them once: the listing rule
// quoted inside the string instead of concatenated into it. The stray quotes reach
// PostgreSQL as they are and the query answers "syntax error at or near".
func TestSessionListingQueriesAreConcatenated(t *testing.T) {
	queries := map[string]string{
		"uiSessionsListQuery":    uiSessionsListQuery(),
		"pulseOpenSessionsQuery": pulseOpenSessionsQuery(),
	}
	for name, text := range queries {
		if strings.Contains(text, `"`) {
			t.Fatalf("%s still carries a double quote: the rule is quoted, not concatenated", name)
		}
		if strings.Contains(text, "SessionListed") {
			t.Fatalf("%s carries the name of the rule instead of its text", name)
		}
		if !strings.Contains(text, "CASE WHEN") || !strings.Contains(text, "'hibernated'") {
			t.Fatalf("%s does not ask the listing rule: no CASE WHEN over the handoff state", name)
		}
		if !strings.Contains(text, "FROM thread_participants tp") ||
			!strings.Contains(text, "t.archived_at IS NULL") {
			t.Fatalf("%s does not require an open, unarchived thread for a sleeping session", name)
		}
	}
}
