package httpapi

import (
	"encoding/json"
	"testing"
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
