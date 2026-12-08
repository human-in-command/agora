package domain

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidateReconnectCode(t *testing.T) {
	validCases := []struct {
		in   string
		want string
	}{
		{"abc123", "abc123"},
		{"  code-with_symbols#1234  ", "code-with_symbols#1234"},
		{strings.Repeat("x", MaxReconnectCodeLength), strings.Repeat("x", MaxReconnectCodeLength)},
	}
	for _, tc := range validCases {
		got, ok := ValidateReconnectCode(tc.in)
		if !ok || got != tc.want {
			t.Errorf("ValidateReconnectCode(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	invalidCases := []string{
		"",
		"   ",
		"code with space",
		"code\twith\ttab",
		"code\nnewline",
		strings.Repeat("x", MaxReconnectCodeLength+1),
	}
	for _, in := range invalidCases {
		if got, ok := ValidateReconnectCode(in); ok || got != "" {
			t.Errorf("ValidateReconnectCode(%q) = (%q, %v), want (\"\", false)", in, got, ok)
		}
	}
}

func TestFormatToolOutageText(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 12, 7, 12, 21, 0, 0, time.UTC)
	old := time.Date(2026, 12, 5, 8, 5, 0, 0, time.UTC)

	if got := FormatToolOutageText("claude-code", "workstation", &recent, now); got != "Claude Code disconnected on workstation since 12h21" {
		t.Errorf("recent outage text = %q", got)
	}
	if got := FormatToolOutageText("claude-code", "workstation", &old, now); got != "Claude Code disconnected on workstation since on 05/12 at 08h05" {
		t.Errorf("old outage text = %q", got)
	}
	if got := FormatToolOutageText("zcode", "", nil, now); got != "ZCode disconnected on its host" {
		t.Errorf("nil since outage text = %q", got)
	}
}

func TestFoldChains(t *testing.T) {
	// Chain: 10 -> 20 -> 30, where 10 was before the window and 20, 30 are seen.
	// Standalone session: 40.
	precedent := map[int64]int64{
		20: 10,
		30: 20,
	}
	fold := FoldChains(precedent, []int64{20, 30, 40, 20})

	if fold.Head[20] != 30 || fold.Head[30] != 30 || fold.Head[40] != 40 {
		t.Fatalf("unexpected Head map: %+v", fold.Head)
	}
	if fold.Root[20] != 10 || fold.Root[30] != 10 || fold.Root[40] != 40 {
		t.Fatalf("unexpected Root map: %+v", fold.Root)
	}
	if fold.HandedOff[30] != 2 || fold.HandedOff[40] != 0 {
		t.Fatalf("unexpected HandedOff map: %+v", fold.HandedOff)
	}
	if !reflect.DeepEqual(fold.Folded[30], []int64{20}) {
		t.Fatalf("Folded[30] = %v, want [20]", fold.Folded[30])
	}
	if len(fold.Folded[40]) != 0 {
		t.Fatalf("Folded[40] = %v, want empty", fold.Folded[40])
	}

	// Cycle safety: 100 -> 101 -> 100 must terminate and pick smallest root (100).
	cyclic := map[int64]int64{100: 101, 101: 100}
	cf := FoldChains(cyclic, []int64{100, 101})
	if cf.Root[100] != 100 || cf.Root[101] != 100 || cf.Head[100] != 101 || cf.Head[101] != 101 {
		t.Fatalf("unexpected cyclic fold: %+v", cf)
	}

	// AccumulateCounts and AccumulateSeries.
	counts := AccumulateCounts(map[int64]int{20: 3, 30: 5, 40: 2}, func(sid int64) int64 { return fold.Head[sid] })
	if counts[30] != 8 || counts[40] != 2 {
		t.Fatalf("unexpected accumulated counts: %+v", counts)
	}
	series := AccumulateSeries(
		map[int64][]int{20: {1, 2}, 30: {3, 4}, 40: {5, 0}},
		func(sid int64) int64 { return fold.Head[sid] },
	)
	if !reflect.DeepEqual(series[30], []int{4, 6}) || !reflect.DeepEqual(series[40], []int{5, 0}) {
		t.Fatalf("unexpected accumulated series: %+v", series)
	}
}
