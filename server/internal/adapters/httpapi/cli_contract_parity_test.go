package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func TestCLIContractSectionHeadingAndTitle(t *testing.T) {
	content := "## Architecture Overview\n\nShort summary paragraph."
	blk := domain.Block{
		ID:        42,
		DeckID:    7,
		ThreadID:  11,
		Position:  1,
		Round:     1,
		Type:      "section",
		Content:   &content,
		Version:   2,
		CreatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 7, 10, 5, 0, 0, time.UTC),
	}
	got := blockToJSON(blk)
	if derefStr(got.Heading) != "Architecture Overview" {
		t.Fatalf("heading=%v, want %q", derefStr(got.Heading), "Architecture Overview")
	}
	if derefStr(got.Title) != "Architecture Overview" {
		t.Fatalf("title=%v, want %q", derefStr(got.Title), "Architecture Overview")
	}
	if derefStr(got.Description) != "Short summary paragraph." {
		t.Fatalf("description=%v, want %q", derefStr(got.Description), "Short summary paragraph.")
	}
}

func TestCLIContractWakeupPresentationAndFields(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	first := now.Add(20 * time.Minute)
	ends := now.Add(2 * time.Hour)
	next := now.Add(40 * time.Minute)
	interval := 1200

	wk := domain.Wakeup{
		ID:              10,
		ThreadID:        99,
		Number:          3,
		Body:            "Check deployment status",
		FirstFireAt:     first,
		IntervalSeconds: &interval,
		EndsAt:          ends,
		NextFireAt:      &next,
		FireCount:       1,
		SetByName:       "worker",
		SetByMachine:    "host-a",
		SetAt:           now,
		State:           "active",
	}

	got := wakeupToJSON(wk, now, nil)
	if got.NextLabel == nil || got.NextLabel == "" {
		t.Fatalf("expected non-empty next_label, got %v", got.NextLabel)
	}
	if got.Cadence == "" {
		t.Fatalf("expected non-empty cadence, got %v", got.Cadence)
	}
	if got.Times != 1 || got.FireCount != 1 {
		t.Fatalf("expected times=1 and fire_count=1, got times=%v fire_count=%v", got.Times, got.FireCount)
	}
	if got.MaxTimes != 6 || got.MaxFires != 6 {
		t.Fatalf("expected max_times=6 and max_fires=6, got max_times=%v max_fires=%v", got.MaxTimes, got.MaxFires)
	}
	if got.SetBy != "worker@host-a" {
		t.Fatalf("set_by=%v, want worker@host-a", got.SetBy)
	}

	oneShot := domain.Wakeup{
		ID:          11,
		ThreadID:    99,
		Number:      4,
		Body:        "Single check",
		FirstFireAt: first,
		EndsAt:      first,
		NextFireAt:  &first,
		FireCount:   0,
		SetAt:       now,
		State:       "active",
	}
	oneGot := wakeupToJSON(oneShot, now, nil)
	if oneGot.MaxTimes != 1 {
		t.Fatalf("one-shot max_times=%v, want 1", oneGot.MaxTimes)
	}
	if oneGot.Cadence == "" {
		t.Fatalf("one-shot cadence should not be empty")
	}
}

func TestCLIContractReactionChangeBool(t *testing.T) {
	added := reactionResultToJSON(app.ReactionResult{
		ThreadID:  5,
		MessageID: 12,
		Emoji:     "✅",
		Set:       true,
		Changed:   true,
	})
	if !added.Change {
		t.Fatalf("expected bool change=true, got %T (%v)", added.Change, added.Change)
	}
	if added.Label != "Approved" {
		t.Fatalf("label=%v, want Approved", added.Label)
	}
	if added.Action != "added" {
		t.Fatalf("action=%v, want added", added.Action)
	}

	unchanged := reactionResultToJSON(app.ReactionResult{
		ThreadID:  5,
		MessageID: 12,
		Emoji:     "👀",
		Set:       true,
		Changed:   false,
	})
	if unchanged.Change {
		t.Fatalf("expected bool change=false, got %T (%v)", unchanged.Change, unchanged.Change)
	}
	if unchanged.Action != "unchanged" {
		t.Fatalf("action=%v, want unchanged", unchanged.Action)
	}
}

func TestCLIContractRequestStatusTextAndDeliveryBlocked(t *testing.T) {
	eta := 15
	res := "done cleanly"
	line := formatRequestStatusLine("reviewer@host-a#abc", "done", &eta, &res)
	if line != "reviewer@host-a#abc: done (ETA 15m) — done cleanly" {
		t.Fatalf("unexpected status line: %q", line)
	}

	if got := deliveryBlockedToJSON(nil, nil); got != nil {
		t.Fatalf("expected nil for nil reason, got %v", got)
	}
	reason := "guard refused delivery"
	since := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	blocked := deliveryBlockedToJSON(&reason, &since)
	if blocked == nil {
		t.Fatalf("expected delivery_blocked, got nil")
	}
	if blocked.Reason != reason {
		t.Fatalf("reason=%v, want %q", blocked.Reason, reason)
	}
	if blocked.Since == nil {
		t.Fatalf("expected non-nil since timestamp")
	}
}

func TestCLIContractCapabilitiesMetricsAgeAndMachinesModels(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 0, 30, 0, time.UTC)
	measured := now.Add(-12 * time.Second)
	model := "claude-sonnet-4-6"
	used := 50000
	maxCtx := 200000
	view, ok := buildSessionMetricsView(now, SessionMetricsInput{
		Model:       &model,
		AgentType:   "claude-code",
		ContextUsed: &used,
		ContextMax:  &maxCtx,
		MeasuredAt:  &measured,
	}).(sessionMetricsMeasured)
	if !ok {
		t.Fatalf("expected measured metrics view, got nil")
	}
	if view.AgeS == nil || *view.AgeS != 12 {
		t.Fatalf("age_s=%v, want 12", view.AgeS)
	}

	declAny := map[string]any{
		"modeles": []any{
			map[string]any{"id": "claude-sonnet-4-6", "defaut": true, "fenetre": 200000},
			map[string]any{"id": "claude-opus-4-6", "defaut": false, "fenetre": 1000000},
		},
	}
	declBytes, err := json.Marshal(declAny)
	if err != nil {
		t.Fatal(err)
	}
	var decl map[string]json.RawMessage
	if err := json.Unmarshal(declBytes, &decl); err != nil {
		t.Fatal(err)
	}
	descs := normalizeInstallationDeclarationModels(decl, "claude-code")
	var models []map[string]any
	if err := json.Unmarshal(decl["models"], &models); err != nil || len(models) != 2 {
		t.Fatalf("expected 2 normalized models, got %v", string(decl["models"]))
	}
	firstModel := models[0]
	if firstModel["default"] != true || firstModel["window"] != float64(200000) {
		t.Fatalf("unexpected normalized first model: %v", firstModel)
	}
	if _, exists := descs["claude-sonnet-4-6"]; !exists {
		t.Fatalf("expected model_descriptions entry for claude-sonnet-4-6, got %v", descs)
	}

	launchOut := launchResultToJSON(app.LaunchSessionResult{
		Action:     domain.Action{ID: 77, State: "pending"},
		ChosenTool: "codex",
		ThreadID:   42,
	})
	if launchOut.Tool != "codex" || launchOut.Action.Tool == nil || *launchOut.Action.Tool != "codex" {
		t.Fatalf("expected tool=codex on top-level and action, got %v", launchOut)
	}
}
