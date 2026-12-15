package httpapi

import "testing"

func TestNormalizeSystemEvent_GoContractPreserved(t *testing.T) {
	t.Run("handoff invited event preserves releve, ancienne, handoff_id, and trigger", func(t *testing.T) {
		raw := map[string]any{
			"by":                     "handoff",
			"handoff_id":             852,
			"predecessor":            "claude-code@host-a#old12",
			"invited":                "claude-code@host-a#new34",
			"predecessor_session_id": 100,
			"successor_session_id":   101,
			"trigger":                "auto",
			"context":                312000,
			"threshold":              300000,
		}
		ev, norm := normalizeSystemEvent("invited", raw, "handoff: claude-code@host-a#old12 handed over to claude-code@host-a#new34", "")
		if ev != "invited" || norm == nil {
			t.Fatalf("handoff invited event was stripped: ev=%q norm=%v", ev, norm)
		}
		if norm["par"] != "relais" {
			t.Errorf("expected par=relais, got %v", norm["par"])
		}
		if norm["releve"] != "claude-code@host-a#new34" {
			t.Errorf("expected releve=claude-code@host-a#new34, got %v", norm["releve"])
		}
		if norm["ancienne"] != "claude-code@host-a#old12" {
			t.Errorf("expected ancienne=claude-code@host-a#old12, got %v", norm["ancienne"])
		}
		if norm["declencheur"] != "auto" {
			t.Errorf("expected declencheur=auto, got %v", norm["declencheur"])
		}
		if norm["handoff_id"] != 852 {
			t.Errorf("expected handoff_id=852, got %v", norm["handoff_id"])
		}
	})

	t.Run("handoff lifecycle stage events preserve stage, hibernated, ancienne, and handoff_id without releve", func(t *testing.T) {
		depRaw := map[string]any{
			"by":          "handoff",
			"stage":       "note_deposited",
			"hibernated":  true,
			"handoff_id":  853,
			"predecessor": "claude-code@host-a#Worker",
			"trigger":     "hibernate",
		}
		ev, norm := normalizeSystemEvent("invited", depRaw, "handoff: claude-code@host-a#Worker deposited its handoff note (automatic warm hibernation, woken automatically by the next message)", "")
		if ev != "invited" || norm == nil {
			t.Fatalf("note_deposited event was stripped: ev=%q norm=%v", ev, norm)
		}
		if norm["par"] != "relais" || norm["stage"] != "note_deposited" || norm["hibernated"] != true || norm["ancienne"] != "claude-code@host-a#Worker" {
			t.Errorf("unexpected note_deposited norm=%v", norm)
		}

		launchRaw := map[string]any{
			"by":          "handoff",
			"stage":       "launch_requested",
			"handoff_id":  853,
			"predecessor": "claude-code@host-a#Worker",
			"action_id":   99,
		}
		ev2, norm2 := normalizeSystemEvent("invited", launchRaw, "handoff: successor launched for claude-code@host-a#Worker", "")
		if ev2 != "invited" || norm2 == nil {
			t.Fatalf("launch_requested event was stripped: ev=%q norm=%v", ev2, norm2)
		}
		if norm2["par"] != "relais" || norm2["stage"] != "launch_requested" || norm2["ancienne"] != "claude-code@host-a#Worker" {
			t.Errorf("unexpected launch_requested norm=%v", norm2)
		}
	})

	t.Run("credit_exhausted invited event preserves utilisation and fenetre", func(t *testing.T) {
		raw := map[string]any{
			"by":          "credit_exhausted",
			"session":     "claude-code@host-a#abc12",
			"provider":    "anthropic",
			"window":      "5h",
			"utilization": 98,
		}
		ev, norm := normalizeSystemEvent("invited", raw, "credit exhausted", "")
		if ev != "invited" || norm == nil {
			t.Fatalf("credit_exhausted event was stripped: ev=%q norm=%v", ev, norm)
		}
		if norm["par"] != "credit_epuise" || norm["fenetre"] != "5h" || norm["utilisation"] != 98 {
			t.Errorf("unexpected credit_exhausted norm=%v", norm)
		}
	})

	t.Run("zdr line keeps its fields for the interface", func(t *testing.T) {
		raw := map[string]any{"by": "zdr", "subscription": "anthropic", "label": "Claude Code", "client": false}
		ev, norm := normalizeSystemEvent("invited", raw, "Claude Code is not ZDR", "")
		if ev != "invited" || norm["par"] != "zdr" || norm["label"] != "Claude Code" {
			t.Fatalf("zdr line was stripped: ev=%q norm=%v", ev, norm)
		}
	})

	t.Run("launch joined event attributes join to spawned session, not requester", func(t *testing.T) {
		raw := map[string]any{
			"by":         "launch",
			"who":        "operator@agora",
			"invited":    "claude-code@host-a#spw99",
			"action":     42,
			"session_id": 555,
		}
		ev, norm := normalizeSystemEvent("joined", raw, "joined: session spawned by operator@agora (claude-code@host-a#spw99)", "operator@agora")
		if ev != "joined" || norm == nil {
			t.Fatalf("launch joined event was stripped: ev=%q norm=%v", ev, norm)
		}
		if norm["qui"] != "claude-code@host-a#spw99" {
			t.Errorf("expected qui=claude-code@host-a#spw99, got %v", norm["qui"])
		}
	})
}
