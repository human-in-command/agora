package httpapi

import (
	"encoding/json"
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
	m, ok := raw.(sessionMetricsMeasured)
	if !ok {
		t.Fatalf("expected measured metrics view, got %T", raw)
	}
	if m.ContextMax == nil || *m.ContextMax != 1_048_576 {
		t.Fatalf("expected context_max 1048576, got %v", m.ContextMax)
	}
	if m.Percent == nil || *m.Percent != 8 {
		t.Fatalf("expected percent 8, got %v", m.Percent)
	}
	if derefStrPtr(m.ContextMaxSource) != "connector" {
		t.Fatalf("expected context_max_source connector, got %v", m.ContextMaxSource)
	}
	if m.Stale != false {
		t.Fatalf("expected stale=false, got %v", m.Stale)
	}
	if m.ValueStale != true {
		t.Fatalf("expected value_stale=true for 2h-old measured_for, got %v", m.ValueStale)
	}
	if m.InTurn == nil || *m.InTurn != true {
		t.Fatalf("expected fresh in_turn=true, got %v", m.InTurn)
	}

	// Cumulative tool (cursor-agent) must never emit percent.
	cumRaw := buildSessionMetricsView(now, SessionMetricsInput{
		Model:       strPtr("claude-opus-5-5"),
		AgentType:   "cursor-agent",
		ContextUsed: intPtr(500_000),
		MeasuredAt:  &freshAt,
	})
	cum, ok := cumRaw.(sessionMetricsMeasured)
	if !ok {
		t.Fatalf("expected measured metrics view, got %T", cumRaw)
	}
	if cum.Nature != "cumulative" || cum.Percent != nil {
		t.Fatalf("expected cumulative with nil percent, got %+v", cum)
	}

	// Failed metric returns failure shape with nil gauge fields.
	failRaw := buildSessionMetricsView(now, SessionMetricsInput{
		Model:      strPtr("gemini-4-neon-medium"),
		AgentType:  "gemini",
		State:      strPtr("failed"),
		Reason:     strPtr("transcript unreadable"),
		MeasuredAt: &freshAt,
	})
	fail, ok := failRaw.(sessionMetricsFailed)
	if !ok {
		t.Fatalf("expected failed metrics view, got %T", failRaw)
	}
	if fail.State != "failed" || fail.Percent != nil || fail.ContextUsed != nil {
		t.Fatalf("unexpected failed metrics view: %+v", fail)
	}
}

// TestSessionMetricsWireShapes pins the exact JSON keys of both metrics shapes:
// the measured one carries all seventeen keys, the failed one only the eight
// shared ones — the wire must not drift between them.
func TestSessionMetricsWireShapes(t *testing.T) {
	now := time.Date(2026, 12, 2, 13, 30, 0, 0, time.UTC)
	measuredAt := now.Add(-30 * time.Second)
	used := 88_768
	maxCtx := 1_048_576

	measured := buildSessionMetricsView(now, SessionMetricsInput{
		Model: strPtr("gemini-4-neon-medium"), AgentType: "gemini",
		ContextUsed: &used, ContextMax: &maxCtx, MeasuredAt: &measuredAt, InTurn: boolPtr(true),
	})
	mb, err := json.Marshal(measured)
	if err != nil {
		t.Fatalf("marshal measured: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(mb, &m); err != nil {
		t.Fatalf("unmarshal measured: %v", err)
	}
	wantMeasuredKeys := []string{
		"model", "nature", "state", "reason", "context_used", "context_max",
		"context_max_source", "context_max_reliability", "context_max_note",
		"percent", "in_turn_measured", "in_turn", "measured_at", "measured_for",
		"age_s", "stale", "value_stale",
	}
	if len(m) != len(wantMeasuredKeys) {
		t.Fatalf("measured shape has %d keys, want %d: %s", len(m), len(wantMeasuredKeys), mb)
	}
	for _, k := range wantMeasuredKeys {
		if _, ok := m[k]; !ok {
			t.Fatalf("measured shape missing key %q: %s", k, mb)
		}
	}

	failed := buildSessionMetricsView(now, SessionMetricsInput{
		Model: strPtr("m"), AgentType: "gemini", State: strPtr("failed"), MeasuredAt: &measuredAt,
	})
	fb, err := json.Marshal(failed)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var f map[string]json.RawMessage
	if err := json.Unmarshal(fb, &f); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	wantFailedKeys := []string{"model", "nature", "state", "reason", "measured_at", "context_used", "context_max", "percent"}
	if len(f) != len(wantFailedKeys) {
		t.Fatalf("failed shape has %d keys, want %d: %s", len(f), len(wantFailedKeys), fb)
	}
	for _, k := range wantFailedKeys {
		if _, ok := f[k]; !ok {
			t.Fatalf("failed shape missing key %q: %s", k, fb)
		}
	}

	// A nil view encodes to null, like the former nil map value.
	if nb, _ := json.Marshal(buildSessionMetricsView(now, SessionMetricsInput{})); string(nb) != "null" {
		t.Fatalf("empty metrics view = %s, want null", nb)
	}
}
