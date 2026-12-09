package domain

import (
	"testing"
	"time"
)

func TestNormalizeCommandUsageKeepsNoFreeText(t *testing.T) {
	out := NormalizeCommandUsage([]CommandUsageTotal{
		{Command: "read", Outcome: "ok", Error: "dropped", LeMS: 100, Uses: 2},
		{Command: "write", Outcome: "error", Error: "Some free text", LeMS: 9_000_000, Uses: 9_000_000},
		{Command: "a typed sentence", Outcome: "ok", LeMS: 100, Uses: 1},
		{Command: "read", Outcome: "maybe", LeMS: 100, Uses: 1},
		{Command: "read", Outcome: "ok", LeMS: 0, Uses: 1},
		{Command: "read", Outcome: "ok", LeMS: 100, Uses: -1},
	})
	want := []CommandUsageTotal{
		{Command: "read", Outcome: "ok", LeMS: 100, Uses: 2},
		{Command: "write", Outcome: "error", Error: "other", LeMS: 600_000, Uses: 100_000},
	}
	if len(out) != len(want) || out[0] != want[0] || out[1] != want[1] {
		t.Fatalf("got %+v", out)
	}
}

func TestCommandUsageSince(t *testing.T) {
	got := CommandUsageSince(time.Date(2026, 12, 3, 23, 59, 0, 0, time.UTC), 7)
	if want := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("got %s", got)
	}
}

func TestBuildCommandUsageWindow(t *testing.T) {
	w := BuildCommandUsageWindow(7, []CommandUsageCount{
		{Command: "write", Outcome: "ok", LeMS: 100, Uses: 50},
		{Command: "write", Outcome: "ok", LeMS: 250, Uses: 44},
		{Command: "write", Outcome: "ok", LeMS: 4000, Uses: 6},
		{Command: "write", Outcome: "refused", Error: "not_received", LeMS: 100, Uses: 60},
		{Command: "write", Outcome: "error", Error: "usage", LeMS: 50, Uses: 30},
		{Command: "write", Outcome: "error", Error: "http_500", LeMS: 50, Uses: 10},
		{Command: "read", Outcome: "error", Error: "usage", LeMS: 50, Uses: 1},
	}, []CommandAgentCount{
		{AgentID: 2, AgentHandle: "quiet@box", Outcome: "ok", Uses: 1},
		{AgentID: 1, AgentHandle: "busy@box", Outcome: "ok", Uses: 8},
		{AgentID: 1, AgentHandle: "busy@box", Outcome: "error", Uses: 2},
	})
	if w.Totals.Uses != 201 || w.Totals.Refused != 60 || w.Totals.Errors != 41 {
		t.Fatalf("totals %+v", w.Totals)
	}
	if len(w.ByCommand) != 2 || w.ByCommand[0].Command != "write" {
		t.Fatalf("commands %+v", w.ByCommand)
	}
	c := w.ByCommand[0]
	if *c.FailureRate != 0.2 {
		t.Fatalf("refusals must not count as failures: %v", *c.FailureRate)
	}
	if *c.P50MS != 100 || *c.P95MS != 4000 {
		t.Fatalf("durations %d %d", *c.P50MS, *c.P95MS)
	}
	if len(c.TopErrors) != 2 || c.TopErrors[0] != (CommandError{"usage", 30}) {
		t.Fatalf("errors %+v", c.TopErrors)
	}
	if w.ByCommand[1].P50MS != nil {
		t.Fatal("no run that worked: no duration")
	}
	if len(w.ByAgent) != 2 || w.ByAgent[0].AgentHandle != "busy@box" || *w.ByAgent[0].FailureRate != 0.2 {
		t.Fatalf("agents %+v", w.ByAgent)
	}
	if e := BuildCommandUsageWindow(30, nil, nil); e.ByCommand == nil || e.ByAgent == nil || e.Totals.FailureRate != nil {
		t.Fatalf("empty window %+v", e)
	}
}
