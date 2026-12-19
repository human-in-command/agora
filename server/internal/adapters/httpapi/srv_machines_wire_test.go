package httpapi

import (
	"encoding/json"
	"testing"

	"odea/server/internal/domain"
)

func TestSrvMachinesLaunchScopeAndWeightWireParity(t *testing.T) {
	t.Parallel()

	scopeBefore := map[string]any{
		"id":                 int64(12),
		"machine":            "alpha<1>&2",
		"launches_elsewhere": true,
	}
	scopeAfter := machineLaunchesElsewhereResponse{
		ID:                12,
		LaunchesElsewhere: true,
		Machine:           "alpha<1>&2",
	}
	assertSameJSONValue(t, "launch_scope", scopeBefore, scopeAfter)
	if b, a := wireBytes(t, scopeBefore), wireBytes(t, scopeAfter); b != a {
		t.Errorf("launch_scope wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}

	weightBefore := map[string]any{
		"account_id": int64(7),
		"provider":   "anthropic",
		"weight":     domain.WeightMore,
	}
	weightAfter := toolAccountWeightResponse{
		AccountID: 7,
		Provider:  "anthropic",
		Weight:    domain.WeightMore,
	}
	assertSameJSONValue(t, "launch_weight", weightBefore, weightAfter)
	if b, a := wireBytes(t, weightBefore), wireBytes(t, weightAfter); b != a {
		t.Errorf("launch_weight wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}
}

func TestSrvMachinesChoicesWireParity(t *testing.T) {
	t.Parallel()

	emptyBefore := map[string]any{
		"choices": map[string]map[string]map[string]string{},
		"items":   []map[string]any{},
		"count":   0,
	}
	emptyAfter := machineChoicesResponse{
		Choices: map[string]map[string]map[string]string{},
		Count:   0,
		Items:   []machineChoiceItem{},
	}
	assertSameJSONValue(t, "choices_empty", emptyBefore, emptyAfter)
	if b, a := wireBytes(t, emptyBefore), wireBytes(t, emptyAfter); b != a {
		t.Errorf("choices_empty wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}

	populatedBefore := map[string]any{
		"choices": map[string]map[string]map[string]string{
			"host<1>": {"tool": {"claude": "confirmed"}},
		},
		"items": []map[string]any{
			{
				"id":         int64(5),
				"machine":    "host<1>",
				"kind":       "tool",
				"key":        "claude",
				"state":      "confirmed",
				"decided_at": "2026-12-19T18:00:00Z",
				"decided_by": "op&1",
			},
		},
		"count": 1,
	}
	populatedAfter := machineChoicesResponse{
		Choices: map[string]map[string]map[string]string{
			"host<1>": {"tool": {"claude": "confirmed"}},
		},
		Count: 1,
		Items: []machineChoiceItem{
			{
				DecidedAt: "2026-12-19T18:00:00Z",
				DecidedBy: "op&1",
				ID:        5,
				Key:       "claude",
				Kind:      "tool",
				Machine:   "host<1>",
				State:     "confirmed",
			},
		},
	}
	assertSameJSONValue(t, "choices_populated", populatedBefore, populatedAfter)
	if b, a := wireBytes(t, populatedBefore), wireBytes(t, populatedAfter); b != a {
		t.Errorf("choices_populated wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}
}

func TestSrvMachinesBrowseWireParity(t *testing.T) {
	t.Parallel()

	emptyBefore := map[string]any{
		"action_id":  int64(101),
		"entries":    []any{},
		"machine":    "workstation",
		"parent":     nil,
		"path":       nil,
		"repository": nil,
		"root":       nil,
		"roots":      []string{},
		"to_approve": nil,
		"tool":       "claude",
		"truncated":  nil,
	}
	emptyAfter := machineBrowseResponse{
		ActionID:   101,
		Entries:    json.RawMessage("[]"),
		Machine:    "workstation",
		Parent:     json.RawMessage("null"),
		Path:       json.RawMessage("null"),
		Repository: json.RawMessage("null"),
		Root:       json.RawMessage("null"),
		Roots:      []string{},
		ToApprove:  json.RawMessage("null"),
		Tool:       "claude",
		Truncated:  json.RawMessage("null"),
	}
	assertSameJSONValue(t, "browse_empty", emptyBefore, emptyAfter)
	if b, a := wireBytes(t, emptyBefore), wireBytes(t, emptyAfter); b != a {
		t.Errorf("browse_empty wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}

	filledBefore := map[string]any{
		"action_id":  int64(102),
		"entries":    []map[string]any{{"name": "a&b<c", "kind": "dir"}},
		"machine":    "workstation",
		"parent":     "/src",
		"path":       "/src/a&b<c",
		"repository": true,
		"root":       "/src",
		"roots":      []string{"/src"},
		"to_approve": false,
		"tool":       "claude",
		"truncated":  false,
	}
	filledAfter := machineBrowseResponse{
		ActionID:   102,
		Entries:    json.RawMessage(`[{"name":"a&b<c","kind":"dir"}]`),
		Machine:    "workstation",
		Parent:     json.RawMessage(`"/src"`),
		Path:       json.RawMessage(`"/src/a&b<c"`),
		Repository: json.RawMessage(`true`),
		Root:       json.RawMessage(`"/src"`),
		Roots:      []string{"/src"},
		ToApprove:  json.RawMessage(`false`),
		Tool:       "claude",
		Truncated:  json.RawMessage(`false`),
	}
	assertSameJSONValue(t, "browse_filled", filledBefore, filledAfter)
}
