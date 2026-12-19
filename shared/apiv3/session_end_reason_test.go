package apiv3

import "testing"

func TestParseSessionEndReason(t *testing.T) {
	t.Parallel()

	for _, r := range AllSessionEndReasons() {
		got, err := ParseSessionEndReason(string(r))
		if err != nil || got != r {
			t.Fatalf("ParseSessionEndReason(%q) = (%q, %v), want (%q, nil)", r, got, err, r)
		}
	}

	if got, err := ParseSessionEndReason("  Stop_Requested "); err != nil || got != SessionEndStopRequested {
		t.Fatalf("trimmed/cased: got (%q, %v), want (%q, nil)", got, err, SessionEndStopRequested)
	}

	for _, bad := range []string{"", "   ", "banana", "session ended by operator"} {
		if got, err := ParseSessionEndReason(bad); err == nil {
			t.Fatalf("ParseSessionEndReason(%q) = %q, expected error", bad, got)
		}
	}
}

func TestSessionEndReasonsLists(t *testing.T) {
	t.Parallel()

	all := AllSessionEndReasons()
	if len(all) != 9 {
		t.Fatalf("AllSessionEndReasons() length = %d, want 9", len(all))
	}
	seenAll := make(map[SessionEndReason]bool, len(all))
	for _, r := range all {
		if !r.Valid() {
			t.Fatalf("%q must be Valid()", r)
		}
		if seenAll[r] {
			t.Fatalf("duplicate in AllSessionEndReasons(): %q", r)
		}
		seenAll[r] = true
	}

	written := WrittenSessionEndReasons()
	if len(written) != 7 {
		t.Fatalf("WrittenSessionEndReasons() length = %d, want 7", len(written))
	}
	seenWritten := make(map[SessionEndReason]bool, len(written))
	for _, r := range written {
		if !r.Valid() || !r.IsWritten() {
			t.Fatalf("%q must be Valid() and IsWritten()", r)
		}
		if seenWritten[r] {
			t.Fatalf("duplicate in WrittenSessionEndReasons(): %q", r)
		}
		seenWritten[r] = true
	}

	for _, legacy := range []SessionEndReason{SessionEndDetached, SessionEndRestarted} {
		if !legacy.Valid() {
			t.Fatalf("legacy %q must be Valid()", legacy)
		}
		if legacy.IsWritten() || seenWritten[legacy] {
			t.Fatalf("legacy %q must not be in WrittenSessionEndReasons()", legacy)
		}
	}

	if SessionEndReason("").Valid() || SessionEndReason("banana").Valid() {
		t.Fatal("empty and unknown reasons must not be Valid()")
	}
}
