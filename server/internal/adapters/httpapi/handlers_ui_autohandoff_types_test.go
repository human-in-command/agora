package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// The auto-handoff payload is a pointer on purpose: the sessions-list caller
// ignores the read error, and a failed read must still encode as null in the
// list answer — the exact contract of the former nil map (#986 review).
func TestAutoHandoffPayloadNilEncodesNullInSessionsList(t *testing.T) {
	var payload *autoHandoffSettingsResponse // failed read, error ignored by the caller
	raw, err := json.Marshal(uiSessionsListResponse{AutoHandoff: payload})
	if err != nil {
		t.Fatalf("marshal sessions list: %v", err)
	}
	if body := string(raw); !strings.Contains(body, `"auto_handoff":null`) {
		t.Fatalf("nil payload must encode as null, got: %s", body)
	}
}

// The typed payload reproduces the former map's JSON: every key always
// present, the two fallback fields null when unset, non-nil slices for
// proposed/tools.
func TestAutoHandoffPayloadJSONContract(t *testing.T) {
	payload := &autoHandoffSettingsResponse{
		Active: true, Threshold: 300000,
		Proposed: []int{150000, 200000},
		Tools:    []string{"claude-code", "gemini"},
		Today:    2,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		`"active":true`, `"threshold":300000`, `"on_unavailable":false`,
		`"wakeups_paused":false`, `"warm_hibernate_enabled":false`,
		`"warm_hibernate_idle_minutes":0`, `"warm_hibernate_context_min":0`,
		`"warm_hibernate_fallback_requests":null`, `"warm_hibernate_fallback_tokens":null`,
		`"default":0`, `"min":0`, `"max":0`,
		`"proposed":[150000,200000]`, `"tools":["claude-code","gemini"]`, `"today":2`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("payload JSON missing %s, got: %s", want, body)
		}
	}
}
