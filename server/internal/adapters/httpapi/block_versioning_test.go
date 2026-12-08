package httpapi

import "testing"

func TestDerivePreviousVerdictAndContent(t *testing.T) {
	// Block was kept at v2 with "Old text", then edited in place to v3 with "New text" (status reset to to_review).
	hist := []blockVersionSnapshot{
		{Version: 3, Status: strPtr("to_review"), Content: strPtr("New text")},
		{Version: 2, Status: strPtr("kept"), Content: strPtr("Old text")},
		{Version: 1, Status: strPtr("to_review"), Content: strPtr("Old text")},
	}
	pv, pc := derivePreviousVerdictAndContent(3, "to_review", "New text", hist)
	if pv == nil {
		t.Fatalf("expected previous_verdict, got nil")
	}
	if pv["status"] != "kept" || pv["version"] != 2 {
		t.Fatalf("unexpected previous_verdict: %#v", pv)
	}
	if pc == nil || *pc != "Old text" {
		t.Fatalf("expected previous_content='Old text', got %v", pc)
	}

	// Once reviewer decides v3 ("kept"), previous_verdict should clear while previous_content remains for diff.
	pv2, pc2 := derivePreviousVerdictAndContent(4, "kept", "New text", append([]blockVersionSnapshot{
		{Version: 4, Status: strPtr("kept"), Content: strPtr("New text")},
	}, hist...))
	if pv2 != nil {
		t.Fatalf("expected nil previous_verdict once current block is decided, got %#v", pv2)
	}
	if pc2 == nil || *pc2 != "Old text" {
		t.Fatalf("expected previous_content='Old text' for diff, got %v", pc2)
	}
}

func TestMapStringValHandlesPointersAndStrings(t *testing.T) {
	kept := "kept"
	content := "Updated text"
	var nilPtr *string

	m := map[string]any{
		"status":      &kept,
		"content":     &content,
		"plain":       "hello",
		"nil_pointer": nilPtr,
		"missing_nil": nil,
	}
	if got := mapStringVal(m, "status"); got != "kept" {
		t.Fatalf("expected 'kept' from *string, got %q", got)
	}
	if got := mapStringVal(m, "content"); got != "Updated text" {
		t.Fatalf("expected 'Updated text' from *string, got %q", got)
	}
	if got := mapStringVal(m, "plain"); got != "hello" {
		t.Fatalf("expected 'hello' from string, got %q", got)
	}
	if got := mapStringVal(m, "nil_pointer"); got != "" {
		t.Fatalf("expected empty string from nil *string, got %q", got)
	}
	if got := mapStringVal(m, "missing_nil"); got != "" {
		t.Fatalf("expected empty string from nil, got %q", got)
	}

	// Verify that passing *string fields as produced by blockToJSON clears previous_verdict once decided.
	hist := []blockVersionSnapshot{
		{Version: 2, Status: strPtr("kept"), Content: strPtr("Old text")},
		{Version: 1, Status: strPtr("to_review"), Content: strPtr("Old text")},
	}
	pv, pc := derivePreviousVerdictAndContent(3, mapStringVal(m, "status"), mapStringVal(m, "content"), hist)
	if pv != nil {
		t.Fatalf("expected nil previous_verdict for decided *string status, got %#v", pv)
	}
	if pc == nil || *pc != "Old text" {
		t.Fatalf("expected previous_content='Old text', got %v", pc)
	}
}
