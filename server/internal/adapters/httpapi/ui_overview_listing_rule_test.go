package httpapi

import (
	"strings"
	"testing"
)

// TestOverviewSessionsQueryAsksTheListingRule reads the text of the Network view's
// query: a sleeping session is listed there by the same rule as in the sessions list
// and `odea pulse` (sqllisting.SessionListed), and the rule is concatenated into the
// statement rather than quoted inside it.
func TestOverviewSessionsQueryAsksTheListingRule(t *testing.T) {
	text := uiOverviewSessionsSQL()
	if strings.Contains(text, `"`) {
		t.Fatalf("the overview query carries a double quote: the rule is quoted, not concatenated")
	}
	if strings.Contains(text, "SessionListed") {
		t.Fatalf("the overview query carries the name of the rule instead of its text")
	}
	if !strings.Contains(text, "CASE WHEN") || !strings.Contains(text, "'hibernated'") {
		t.Fatalf("the overview query does not ask the listing rule: no CASE WHEN over the handoff state")
	}
	if !strings.Contains(text, "FROM thread_participants tp") || !strings.Contains(text, "t.archived_at IS NULL") {
		t.Fatalf("the overview query does not require an open, unarchived thread for a sleeping session")
	}
}
