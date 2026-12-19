package domain

import (
	"testing"

	"odea/shared/apiv3"
)

func TestResolveObservedEnd(t *testing.T) {
	t.Parallel()

	if got := ResolveObservedEnd(nil); got != apiv3.SessionEndSessionLeft {
		t.Fatalf("ResolveObservedEnd(nil) = %q, want %q", got, apiv3.SessionEndSessionLeft)
	}

	empty := apiv3.SessionEndReason("")
	if got := ResolveObservedEnd(&empty); got != apiv3.SessionEndSessionLeft {
		t.Fatalf("ResolveObservedEnd(empty) = %q, want %q", got, apiv3.SessionEndSessionLeft)
	}

	for _, r := range apiv3.WrittenSessionEndReasons() {
		reason := r
		if got := ResolveObservedEnd(&reason); got != reason {
			t.Fatalf("ResolveObservedEnd(%q) = %q, want %q", reason, got, reason)
		}
	}
}

func TestResumableClosedEndReasons(t *testing.T) {
	t.Parallel()

	reasons := ResumableClosedEndReasons()
	if len(reasons) != 8 {
		t.Fatalf("ResumableClosedEndReasons() length = %d, want 8", len(reasons))
	}
	seen := make(map[apiv3.SessionEndReason]bool, len(reasons))
	for _, r := range reasons {
		if !r.Valid() {
			t.Fatalf("%q must be Valid()", r)
		}
		if r == apiv3.SessionEndRestarted {
			t.Fatal("restarted must not be resumable")
		}
		if seen[r] {
			t.Fatalf("duplicate in ResumableClosedEndReasons(): %q", r)
		}
		seen[r] = true
	}
	for _, r := range apiv3.WrittenSessionEndReasons() {
		if !seen[r] {
			t.Fatalf("written reason %q must be resumable", r)
		}
	}
	if !seen[apiv3.SessionEndDetached] {
		t.Fatal("legacy detached must remain resumable")
	}
}
