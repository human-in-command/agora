package httpapi

import (
	"encoding/json"
	"testing"

	"agora/server/internal/domain"
)

// TestDeckFeedbackActionJSONWireShape pins the answer of a feedback send and of a
// validate, with and without a posted message. The expected strings were
// produced by the map-based encoder before the answer became a typed struct.
func TestDeckFeedbackActionJSONWireShape(t *testing.T) {
	msg := int64(77)
	cases := map[string]struct {
		in   deckFeedbackActionResponse
		want string
	}{
		"send": {
			deckFeedbackActionToJSON("send", 11, 20, &msg, "read", []string{}),
			`{"action":"send","comment":"read","document_id":11,"message_id":77,"resuming":true,"state":"open","thread_id":20,"woken":[]}`,
		},
		"validate_without_message": {
			deckFeedbackActionToJSON("validate", 11, 20, nil, "decided", []string{"agent-a", "agent-b"}),
			`{"action":"validate","comment":"decided","document_id":11,"message_id":null,"resuming":false,"state":"filed","thread_id":20,"woken":["agent-a","agent-b"]}`,
		},
		"validate_with_message": {
			deckFeedbackActionToJSON("validate", 11, 20, &msg, "read", []string{}),
			`{"action":"validate","comment":"read","document_id":11,"message_id":77,"resuming":false,"state":"filed","thread_id":20,"woken":[]}`,
		},
	}
	for name, c := range cases {
		raw, err := json.Marshal(c.in)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != c.want {
			t.Errorf("%s: feedback action JSON changed\n got: %s\nwant: %s", name, raw, c.want)
		}
	}
}

// TestBuildDeckFeedbackMessage pins the thread message and the event data of a
// feedback send, with remarks and without. The expected values follow what the
// handler built inline before the message was split out.
func TestBuildDeckFeedbackMessage(t *testing.T) {
	deck := domain.Deck{ID: 5, ThreadID: 20, Title: "Plan", Nature: "read"}
	content, data := buildDeckFeedbackMessage(20, deck, "Louis", []domain.BlockRemark{{ID: 1, Body: "Seule"}})
	wantContent := "Louis sent feedback on \"Plan\" (1 remark) — odea deck read 20 5\n- **Remarks (1)**:\n  - Global: Seule"
	if content != wantContent {
		t.Errorf("content changed\n got: %q\nwant: %q", content, wantContent)
	}
	raw, _ := json.Marshal(data)
	wantData := `{"detail":"- **Remarks (1)**:\n  - Global: Seule","document":5,"fil":20,"par":"humain","qui":"Louis","resume":"1 remark","retours":true,"round":1,"titre":"Plan","travail":true}`
	if string(raw) != wantData {
		t.Errorf("event data changed\n got: %s\nwant: %s", raw, wantData)
	}

	content, data = buildDeckFeedbackMessage(20, domain.Deck{ID: 5, Title: "Plan", Round: 3}, "Louis", nil)
	if want := "Louis sent feedback on \"Plan\" — odea deck read 20 5"; content != want {
		t.Errorf("empty content changed\n got: %q\nwant: %q", content, want)
	}
	raw, _ = json.Marshal(data)
	wantData = `{"document":5,"fil":20,"par":"humain","qui":"Louis","retours":true,"round":3,"titre":"Plan","travail":true}`
	if string(raw) != wantData {
		t.Errorf("empty event data changed\n got: %s\nwant: %s", raw, wantData)
	}
}
