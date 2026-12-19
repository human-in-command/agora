package httpapi

import (
	"encoding/json"
	"testing"
)

// TestDeckFeedbackLookupJSONWireShape pins the feedback round of a deck on the
// wire. The expected strings were produced by the map-based encoder before the
// round became a typed struct.
func TestDeckFeedbackLookupJSONWireShape(t *testing.T) {
	cases := map[string]struct {
		in   deckFeedbackLookup
		want string
	}{
		"with_new_blocks": {deckFeedbackLookup{At: "2026-12-01T10:00:00Z", New: []int64{3, 5}}, `{"at":"2026-12-01T10:00:00Z","new":[3,5]}`},
		"no_new_block":    {deckFeedbackLookup{At: "2026-12-01T10:00:00Z", New: make([]int64, 0)}, `{"at":"2026-12-01T10:00:00Z","new":[]}`},
	}
	for name, c := range cases {
		raw, err := json.Marshal(c.in)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != c.want {
			t.Errorf("%s: feedback JSON changed\n got: %s\nwant: %s", name, raw, c.want)
		}
	}
}
