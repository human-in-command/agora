package cursor

// the nature of cursor's context value — a CUMULATIVE value, checked at the
// source (ContextAfterTurn adds up the tokens of each turn, a compaction is not
// seen: 2.25 M was once displayed for a 1 M window). A cumulative value is never
// compared to a window.

import (
	"testing"

	"agora/connector/internal/contract"
)

func TestReadContextIsACumulative(t *testing.T) {
	a := &Agent{convs: map[string]*conversation{
		"c": {Key: "c", Tokens: &cursorTokens{Context: 2253319, ContextAt: "2026-10-26T22:17:00Z"}},
	}}
	cx, err := a.ReadContext(&contract.LocalSession{Key: "c"})
	if err != nil || cx == nil {
		t.Fatalf("mesure attendue : err %v, %+v", err, cx)
	}
	if cx.Nature != contract.NatureCumulative {
		t.Errorf("nature : %q, veut cumul", cx.Nature)
	}
	if cx.Used != 2253319 || cx.Max != 0 {
		t.Errorf("valeur : %+v", cx)
	}
}
