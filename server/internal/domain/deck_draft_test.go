package domain

import "testing"

// #130: only a first draft is hidden; a deck revised in a later round stays listed.
func TestDeckHiddenAsDraft(t *testing.T) {
	cases := []struct {
		state string
		round int
		want  bool
	}{
		{"draft", 1, true},
		{"draft", 0, true},
		{"draft", 2, false},
		{"draft", 7, false},
		{"ready", 1, false},
		{"reviewed", 3, false},
		{"", 1, false},
	}
	for _, c := range cases {
		if got := DeckHiddenAsDraft(c.state, c.round); got != c.want {
			t.Errorf("DeckHiddenAsDraft(%q, %d) = %v, want %v", c.state, c.round, got, c.want)
		}
	}
}
