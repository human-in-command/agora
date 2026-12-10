package domain

import (
	"strings"
	"testing"
	"time"
)

func subscribed(id int64, sub, models string, at time.Time) Installation {
	caps := `{"present":{"x":1},"models":` + models
	if sub != "" {
		caps += `,"subscription":"` + sub + `"`
	}
	return Installation{ID: id, MachineID: id, Tool: "cursor-agent", MeasuredAt: &at, Capabilities: []byte(caps + "}")}
}

func sharedIDs(inst Installation) string {
	var ids []string
	for _, m := range declaredModels(inst.Capabilities) {
		ids = append(ids, m.id)
	}
	return strings.Join(ids, " ")
}

func TestSubscriptionModelsAreShared(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	got := ShareSubscriptionModels([]Installation{
		subscribed(1, "s1", `["auto",{"id":"a","default":true},{"id":"f","label":"F (NO ZDR)"}]`, now),
		subscribed(2, "s1", `[{"id":"auto","default":true}]`, now),
		subscribed(3, "s1", `["f","b"]`, now),
		subscribed(4, "s2", `["auto"]`, now),                                   // another account of the provider
		subscribed(5, "", `["auto"]`, now),                                     // account not known
		subscribed(6, "s1", `["withdrawn"]`, now.Add(-8*24*time.Hour)),         // a machine left off
		{ID: 7, Tool: "cursor-agent", Capabilities: []byte(`not even a JSON`)}, // unreadable
	})
	for i, want := range []string{"auto a f b", "auto a f b", "f b a", "auto", "auto", "withdrawn a f b"} {
		if ids := sharedIDs(got[i]); ids != want {
			t.Errorf("machine %d: %q, want %q", i+1, ids, want)
		}
	}
	// What one machine declares as not ZDR is not ZDR on the others.
	for _, i := range []int{1, 2} {
		if !modelNotZDR(got[i].Capabilities, "f") {
			t.Errorf("machine %d lost the ZDR mark of f", i+1)
		}
	}
	// A default stays the one of its machine.
	if s := string(got[2].Capabilities); strings.Contains(s, "default") {
		t.Errorf("a default was lent: %s", s)
	}
	if !strings.Contains(string(got[1].Capabilities), `"default":true`) || !strings.Contains(string(got[1].Capabilities), `"present"`) {
		t.Errorf("machine 2 lost what it declares: %s", got[1].Capabilities)
	}
	if string(got[6].Capabilities) != `not even a JSON` {
		t.Errorf("unreadable capabilities changed: %s", got[6].Capabilities)
	}
}

func TestSharingLeavesItsInputAlone(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	in := []Installation{subscribed(1, "s", `["a"]`, now), subscribed(2, "s", `["b"]`, now)}
	before := string(in[0].Capabilities)
	ShareSubscriptionModels(in)
	if string(in[0].Capabilities) != before {
		t.Fatalf("input changed: %s", in[0].Capabilities)
	}
}

// A machine that only knows `auto` picks by level like the others of its subscription.
func TestSharedModelsServeLevels(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	got := ShareSubscriptionModels([]Installation{
		subscribed(1, "s", `["claude-sonnet-5-5-medium"]`, now),
		subscribed(2, "s", `["auto"]`, now),
	})
	if ids := modelsAt(ModelsFor(got[1:]), "cursor-agent", StandardRank); ids != "claude-sonnet-5-5-medium" {
		t.Fatalf("standard = %q", ids)
	}
}

// The label is how Cursor says that a model is not ZDR: a change of form must be seen here.
func TestNotZDRLabel(t *testing.T) {
	for label, want := range map[string]bool{
		"Claude Fable 5.2 1M (NO ZDR)": true, "X (non-ZDR)": true, "X not_zdr": true,
		"Claude Opus 5.5 1M": false, "": false,
	} {
		if got := (declaredModel{id: "m", label: label}).notZDR(); got != want {
			t.Errorf("%q: not ZDR = %v, want %v", label, got, want)
		}
	}
}
