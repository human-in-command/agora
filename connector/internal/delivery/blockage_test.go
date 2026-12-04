package delivery

import (
	"strings"
	"testing"
)

// The reason said to the stream fits within the server's bound, in one line.
func TestBoundBlockage(t *testing.T) {
	if got := boundBlockage("  hors\n dépôt  "); got != "hors dépôt" {
		t.Fatalf("%q", got)
	}
	if got := boundBlockage(strings.Repeat("é", 500)); len([]rune(got)) != maxBlockage {
		t.Fatalf("%d runes", len([]rune(got)))
	}
	if got := boundBlockage(""); got != "" {
		t.Fatalf("%q", got)
	}
}
