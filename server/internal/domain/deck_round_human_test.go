package domain

import "testing"

// #138: while a later round is a draft, a human reads the last delivered round.
func TestDeckRoundForHuman(t *testing.T) {
	cases := []struct {
		state     string
		round     int
		requested int
		want      int
	}{
		{"draft", 3, 0, 2},    // current asked: the last delivered round
		{"draft", 3, 3, 2},    // the draft round asked: the last delivered round
		{"draft", 3, 1, 1},    // an earlier round stands
		{"draft", 1, 0, 0},    // a first draft: nothing delivered, unchanged
		{"ready", 3, 0, 0},    // delivered: the current round
		{"reviewed", 3, 2, 2}, // an earlier round of a reviewed deck stands
	}
	for _, c := range cases {
		if got := DeckRoundForHuman(c.state, c.round, c.requested); got != c.want {
			t.Errorf("DeckRoundForHuman(%q, %d, %d) = %d, want %d", c.state, c.round, c.requested, got, c.want)
		}
	}
}
