package httpapi

import (
	"testing"
	"time"
)

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func TestResolveContextWindowCatalogAndPrecedence(t *testing.T) {
	declaredGemini := []DeclaredModelWindow{
		{ID: "gemini-4-neon-medium", Window: 1_048_576},
		{ID: "account:plan/GLM-5.3", Window: 1_000_000},
	}

	t.Run("explicit context_max wins over all other sources", func(t *testing.T) {
		win := resolveContextWindow("gemini-4-neon-medium", intPtr(500_000), declaredGemini)
		if win.Value == nil || *win.Value != 500_000 {
			t.Fatalf("expected 500000, got %+v", win)
		}
		if win.Source != "adapter" || win.Reliability != "observed" {
			t.Fatalf("expected adapter/observed, got %+v", win)
		}
	})

	t.Run("host-declared installation window resolves gemini-4-neon-medium", func(t *testing.T) {
		win := resolveContextWindow("gemini-4-neon-medium", nil, declaredGemini)
		if win.Value == nil || *win.Value != 1_048_576 {
			t.Fatalf("expected 1048576, got %+v", win)
		}
		if win.Source != "connector" || win.Reliability != "" {
			t.Fatalf("expected connector/empty reliability, got %+v", win)
		}
	})

	t.Run("host-declared bidirectional provider prefix match", func(t *testing.T) {
		win := resolveContextWindow("GLM-5.3", nil, declaredGemini)
		if win.Value == nil || *win.Value != 1_000_000 || win.Source != "connector" {
			t.Fatalf("expected 1000000/connector, got %+v", win)
		}
	})

	t.Run("gemini-4-neon-medium family fallback without host declaration", func(t *testing.T) {
		win := resolveContextWindow("gemini-4-neon-medium", nil, nil)
		if win.Value == nil || *win.Value != 1_048_576 {
			t.Fatalf("expected 1048576, got %+v", win)
		}
		if win.Source != "family" || win.Reliability != "observed" {
			t.Fatalf("expected family/observed, got %+v", win)
		}
	})

	t.Run("claude [1m] suffix resolves to 1M", func(t *testing.T) {
		win := resolveContextWindow("claude-sonnet-4-5[1m]", nil, nil)
		if win.Value == nil || *win.Value != 1_000_000 {
			t.Fatalf("expected 1000000, got %+v", win)
		}
		if win.Source != "modele" || win.Reliability != "official" {
			t.Fatalf("expected modele/official, got %+v", win)
		}
	})

	t.Run("standard claude 200k catalog including dated snapshot", func(t *testing.T) {
		for _, model := range []string{"claude-haiku-4-5", "claude-haiku-4-5-20251001", "claude-sonnet-4-5"} {
			win := resolveContextWindow(model, nil, nil)
			if win.Value == nil || *win.Value != 200_000 {
				t.Fatalf("model %s: expected 200000, got %+v", model, win)
			}
			if win.Source != "catalogue" || win.Reliability != "official" {
				t.Fatalf("model %s: expected catalogue/official, got %+v", model, win)
			}
		}
	})

	t.Run("unknown model returns nil value with note", func(t *testing.T) {
		win := resolveContextWindow("custom-local-model", nil, nil)
		if win.Value != nil || win.Source != "" || win.Note == "" {
			t.Fatalf("expected nil value and non-empty note, got %+v", win)
		}
	})
}

func TestBuildSessionMetricsViewPercentAndFlags(t *testing.T) {
	now := time.Date(2026, 12, 2, 13, 30, 0, 0, time.UTC)
	freshAt := now.Add(-30 * time.Second)
	oldFor := now.Add(-2 * time.Hour)

	raw := buildSessionMetricsView(now, SessionMetricsInput{
		Model:       strPtr("gemini-4-neon-medium"),
		AgentType:   "gemini",
		ContextUsed: intPtr(88_768),
		MeasuredAt:  &freshAt,
		MeasuredFor: &oldFor,
		InTurn:      boolPtr(true),
		DeclaredModels: []DeclaredModelWindow{
			{ID: "gemini-4-neon-medium", Window: 1_048_576},
		},
	})
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("expected metrics map, got %T", raw)
	}
	if got := m["context_max"].(*int); got == nil || *got != 1_048_576 {
		t.Fatalf("expected context_max 1048576, got %v", m["context_max"])
	}
	if got, _ := m["percent"].(int); got != 8 {
		t.Fatalf("expected percent 8, got %v", m["percent"])
	}
	if m["context_max_source"] != "connector" {
		t.Fatalf("expected context_max_source connector, got %v", m["context_max_source"])
	}
	if m["stale"] != false {
		t.Fatalf("expected stale=false, got %v", m["stale"])
	}
	if m["value_stale"] != true {
		t.Fatalf("expected value_stale=true for 2h-old measured_for, got %v", m["value_stale"])
	}
	if m["in_turn"] != true {
		t.Fatalf("expected fresh in_turn=true, got %v", m["in_turn"])
	}

	// Cumulative tool (cursor-agent) must never emit percent.
	cumRaw := buildSessionMetricsView(now, SessionMetricsInput{
		Model:       strPtr("claude-opus-5-5"),
		AgentType:   "cursor-agent",
		ContextUsed: intPtr(500_000),
		MeasuredAt:  &freshAt,
	})
	cum := cumRaw.(map[string]any)
	if cum["nature"] != "cumulative" || cum["percent"] != nil {
		t.Fatalf("expected cumulative with nil percent, got %v", cum)
	}

	// Failed metric returns failure shape with nil gauge fields.
	failRaw := buildSessionMetricsView(now, SessionMetricsInput{
		Model:      strPtr("gemini-4-neon-medium"),
		AgentType:  "gemini",
		State:      strPtr("failed"),
		Reason:     strPtr("transcript unreadable"),
		MeasuredAt: &freshAt,
	})
	fail := failRaw.(map[string]any)
	if fail["state"] != "failed" || fail["percent"] != nil || fail["context_used"] != nil {
		t.Fatalf("unexpected failed metrics view: %v", fail)
	}
}
