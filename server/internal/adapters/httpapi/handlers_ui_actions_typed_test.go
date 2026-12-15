package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The typed UI action DTOs must reproduce the exact JSON contract of the
// previous untyped literals: same keys, nulls for nullable fields, omitempty
// for optional ones, and [] for non-nil result slices.
func TestUIActionDTOsJSONContract(t *testing.T) {
	// Posted message: nulls for the author's absent session fields.
	msg := uiPostMessageResponse{
		Message: uiPostedMessage{
			ID: 5, ThreadID: 9, Kind: "message",
			Author:  uiPostedMessageAuthor{Handle: "l@agora", Name: "L", DisplayName: "L", Machine: "interface-l", AgentType: "human", Repo: "aucun"},
			Content: "hi", CreatedAt: "2026-12-15T20:00:00Z",
		},
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal post message: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		`"session_id":null`, `"session_code":null`, `"session_role":null`,
		`"reply_to":null`, `"viewing_doc":null`, `"agent_type":"human"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
	if strings.Contains(body, `"refs"`) {
		t.Fatalf("refs must be omitted when absent: %s", body)
	}

	// Terminate batch: failed entries carry status/reason, done ones state/action_id.
	failed := uiTerminateBatchResult{SessionID: 1, Status: 500, Code: "internal_error", Reason: "orchestration not configured"}
	if failed.OK {
		t.Fatal("failed result must have ok=false")
	}
	rawF, _ := json.Marshal(failed)
	if !strings.Contains(string(rawF), `"ok":false`) || !strings.Contains(string(rawF), `"code":"internal_error"`) {
		t.Fatalf("failed terminate result: %s", rawF)
	}
	batch := uiTerminateBatchResponse{Results: make([]uiTerminateBatchResult, 0), Done: 0, Refused: 0}
	rawB, _ := json.Marshal(batch)
	if !strings.Contains(string(rawB), `"results":[]`) {
		t.Fatalf("empty batch must serialize []: %s", rawB)
	}
	actionID := int64(42)
	done := uiTerminateBatchResult{SessionID: 2, OK: true, State: "requested", ActionID: &actionID}
	rawD, _ := json.Marshal(done)
	if !strings.Contains(string(rawD), `"ok":true`) || !strings.Contains(string(rawD), `"action_id":42`) || !strings.Contains(string(rawD), `"state":"requested"`) {
		t.Fatalf("done terminate result: %s", rawD)
	}

	// Handoff batch: same shape discipline.
	hid := int64(7)
	hb := uiHandoffBatchResult{SessionID: 3, OK: true, HandoffID: &hid, State: "requested"}
	rawH, _ := json.Marshal(hb)
	if !strings.Contains(string(rawH), `"ok":true`) || !strings.Contains(string(rawH), `"handoff_id":7`) || strings.Contains(string(rawH), `"status"`) {
		t.Fatalf("handoff result must omit status when absent: %s", rawH)
	}

	// Handoff note: null deposited_at, body and handoff_note mirror each other.
	note := uiHandoffNoteResponse{ID: 1, SessionID: 2, State: "deposited", Body: "n", HandoffNote: "n"}
	rawN, _ := json.Marshal(note)
	if !strings.Contains(string(rawN), `"deposited_at":null`) || !strings.Contains(string(rawN), `"handoff_note":"n"`) {
		t.Fatalf("handoff note: %s", rawN)
	}

	// Close action: seen and terminal branches.
	rawS, _ := json.Marshal(uiCloseActionSeenResponse{ID: 4, Type: "session_permission", State: "requested", Seen: true})
	if !strings.Contains(string(rawS), `"seen":true`) {
		t.Fatalf("seen response: %s", rawS)
	}
	term := uiCloseActionResponse{ID: 4, Type: "session_compact", State: "done", FinishedAt: uiActionFinishedAt(time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC))}
	rawT, _ := json.Marshal(term)
	if !strings.Contains(string(rawT), `"finished_at":"2026-12-15T20:00:00Z"`) {
		t.Fatalf("terminal response: %s", rawT)
	}

	// Installation code: machine omitted unless set.
	inst := uiInstallationCodeResponse{Code: "ABCD-EFGH", ExpiresAt: "2026-12-15T20:10:00Z", ExpiresIn: 600,
		Commands: map[string]string{"unix": "curl", "windows": "irm"}}
	rawI, _ := json.Marshal(inst)
	if strings.Contains(string(rawI), `"machine"`) {
		t.Fatalf("machine must be omitted when unset: %s", rawI)
	}
	inst.Machine = "host-a"
	rawI2, _ := json.Marshal(inst)
	if !strings.Contains(string(rawI2), `"machine":"host-a"`) {
		t.Fatalf("machine must appear when set: %s", rawI2)
	}

	// Role/effort responses keep their exact key sets.
	rawR, _ := json.Marshal(uiSetSessionRoleResponse{ID: 9, SessionID: 9, Code: "abcde", Role: "dev"})
	for _, want := range []string{`"id":9`, `"session_id":9`, `"code":"abcde"`, `"role":"dev"`} {
		if !strings.Contains(string(rawR), want) {
			t.Fatalf("role response missing %s: %s", want, rawR)
		}
	}
	rawE, _ := json.Marshal(uiSetSessionEffortResponse{ID: 11, ActionID: 11, State: "requested", SessionID: 9, Reasoning: "high"})
	if !strings.Contains(string(rawE), `"action_id":11`) || !strings.Contains(string(rawE), `"reasoning":"high"`) {
		t.Fatalf("effort response: %s", rawE)
	}
}
