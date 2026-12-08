package domain

import "testing"

func TestAnchorStateThreeStates(t *testing.T) {
	v1 := 1

	// Same version -> intact.
	if got := AnchorState(&v1, 1, "hello world", "different text"); got != AnchorStateIntact {
		t.Fatalf("same version state = %q, want %q", got, AnchorStateIntact)
	}

	// Edited block, quoted passage still present despite Markdown formatting -> found.
	editedMD := "# Heading\n\n- Some **hello** [world](https://example.test) text.\n"
	if got := AnchorState(&v1, 2, "hello world", editedMD); got != AnchorStateFound {
		t.Fatalf("edited block with preserved quote = %q, want %q", got, AnchorStateFound)
	}

	// Shortened selection with ellipsis separator -> found when both ends stay in order.
	longMD := "First paragraph starts here. Middle section changed completely. Final conclusion ends here."
	if got := AnchorState(&v1, 3, "First paragraph"+AnchorCut+"Final conclusion", longMD); got != AnchorStateFound {
		t.Fatalf("cut quote preserved = %q, want %q", got, AnchorStateFound)
	}

	// Shortened selection with reversed order -> modified.
	if got := AnchorState(&v1, 3, "Final conclusion"+AnchorCut+"First paragraph", longMD); got != AnchorStateModified {
		t.Fatalf("cut quote reversed = %q, want %q", got, AnchorStateModified)
	}

	// Quoted passage removed -> modified.
	if got := AnchorState(&v1, 2, "vanished sentence", editedMD); got != AnchorStateModified {
		t.Fatalf("removed quote = %q, want %q", got, AnchorStateModified)
	}

	// Nil anchor version or empty quote -> empty state.
	if got := AnchorState(nil, 2, "hello", editedMD); got != "" {
		t.Fatalf("nil version = %q, want empty", got)
	}
}

func TestExtractAnchorQuote(t *testing.T) {
	if got := ExtractAnchorQuote([]byte(`{"quote":"target passage"}`)); got != "target passage" {
		t.Fatalf("quote key = %q", got)
	}
	if got := ExtractAnchorQuote([]byte(`{"citation":"legacy passage"}`)); got != "legacy passage" {
		t.Fatalf("citation key = %q", got)
	}
	if got := ExtractAnchorQuote([]byte(`invalid`)); got != "" {
		t.Fatalf("invalid json = %q", got)
	}
}
