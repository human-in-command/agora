package domain

import "testing"

func TestPositionsOrderSubscriptions(t *testing.T) {
	models := []AvailableModel{
		{ID: "a-std", Rank: StandardRank, Account: "a", Tool: "ta"},
		{ID: "a-fast", Rank: FastRank, Account: "a", Tool: "ta"},
		{ID: "a-max", Rank: MaxRank, Account: "a", Tool: "ta"},
		{ID: "b-std", Rank: StandardRank, Account: "b", Tool: "tb"},
		{ID: "b-max", Rank: MaxRank, Account: "b", Tool: "tb"},
		{ID: "c-std", Rank: StandardRank, Account: "c", Tool: "tc"},
	}
	used := func(a, b float64) map[string]QuotaAccount {
		return map[string]QuotaAccount{
			"a": {Provider: "a", Quotas: map[string]float64{"5h": a}},
			"b": {Provider: "b", Quotas: map[string]float64{"5h": b}},
		}
	}
	arb := NewDefaultArbiter()
	arb.Positions = map[string]AccountPosition{"b": PositionAfter, "c": PositionNamed}
	for _, tc := range []struct {
		name string
		a, b float64
		rank int
		want string
	}{
		{"the first one, even under pressure", 99, 0, StandardRank, "a-std"},
		{"the next one once it is exhausted", 100, 50, StandardRank, "b-std"},
		{"both exhausted", 100, 100, StandardRank, "a-std"},
		{"max never goes elsewhere on its own", 100, 0, MaxRank, "a-max"},
	} {
		if c := arb.Choose(models, used(tc.a, tc.b), tc.rank, nil, nil); c == nil || c.Model.ID != tc.want {
			t.Errorf("%s: got %+v, want %s", tc.name, c, tc.want)
		}
	}
	// Neither the choice nor the fallback takes a subscription used only when named.
	arb.Positions = map[string]AccountPosition{"a": PositionNamed, "b": PositionNamed, "c": PositionNamed}
	if c := arb.Choose(models, nil, StandardRank, nil, nil); c != nil {
		t.Errorf("picked %+v, want none", c)
	}
	if c := arb.Fallback(models, nil, FastRank, nil, nil); c != nil {
		t.Errorf("fell back on %+v, want none", c)
	}
	if c := arb.AnyPosition().Choose(models, nil, FastRank, nil, nil); c == nil {
		t.Error("naming the tool must be enough")
	}
}

func TestProviderPositionsFollowTheMostReserved(t *testing.T) {
	got := ProviderPositions([]ToolAccount{
		{Provider: "A", Position: PositionFirst}, {Provider: "a", Position: PositionNamed}, {Provider: "a", Position: PositionAfter},
		{Provider: "b"},
	})
	if got["a"] != PositionNamed || got["b"].order() != 0 {
		t.Fatalf("positions = %v", got)
	}
}

func TestParseAccountPosition(t *testing.T) {
	for _, raw := range []string{"first", "after", "named"} {
		if p, ok := ParseAccountPosition(raw); !ok || string(p) != raw {
			t.Errorf("%q = %q, %v", raw, p, ok)
		}
	}
	for _, raw := range []string{"", "First", "last"} {
		if _, ok := ParseAccountPosition(raw); ok {
			t.Errorf("%q accepted", raw)
		}
	}
}
