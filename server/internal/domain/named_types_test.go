package domain

import "testing"

func TestNamedTypesValid(t *testing.T) {
	t.Parallel()
	if !ThreadState("open").Valid() || ThreadState("opened").Valid() {
		t.Fatal("ThreadState.Valid")
	}
	if !WakeMode("poll").Valid() || WakeMode("").Valid() {
		t.Fatal("WakeMode.Valid")
	}
	if !SessionState("will_not_answer").Valid() || SessionState("silent").Valid() {
		t.Fatal("SessionState.Valid")
	}
	if !HandoffTrigger("hibernate").Valid() || HandoffTrigger("x").Valid() {
		t.Fatal("HandoffTrigger.Valid")
	}
	if !RemarkAnchorState("found").Valid() || RemarkAnchorState("").Valid() {
		t.Fatal("RemarkAnchorState.Valid")
	}
	if !BlockVersionOperation("restore").Valid() || BlockVersionOperation("delete").Valid() {
		t.Fatal("BlockVersionOperation.Valid")
	}
	// A value already stored converts and is kept as is.
	if got := ThreadState("legacy"); string(got) != "legacy" {
		t.Fatalf("conversion changed the value: %q", got)
	}
}
