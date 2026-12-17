// The name of a thread, the way the answers put it: the subject first, the
// code where a command takes it (GH #710). A response without a subject keeps
// the bare code — a name is never invented.
package operations

import (
	"strings"
	"testing"
)

func TestThreadRefLeadsWithTheSubject(t *testing.T) {
	if got, want := threadRef("77", "Release checklist"), `"Release checklist" (#77)`; got != want {
		t.Errorf("threadRef = %q, want %q", got, want)
	}
}

func TestThreadRefFallsBackToTheCode(t *testing.T) {
	for _, subject := range []any{nil, "", "   "} {
		if got, want := threadRef("77", subject), "77"; got != want {
			t.Errorf("threadRef(%#v) = %q, want %q", subject, got, want)
		}
	}
}

func TestThreadRefShortensALongSubject(t *testing.T) {
	got := threadRef("77", strings.Repeat("a", 300))
	if !strings.HasSuffix(got, `…" (#77)`) {
		t.Errorf("threadRef kept a 300-rune subject whole: %q", got)
	}
	if n := len([]rune(got)); n > 110 {
		t.Errorf("threadRef held %d runes, want <= 110", n)
	}
}
