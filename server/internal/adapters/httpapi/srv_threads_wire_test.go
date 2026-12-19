package httpapi

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSrvThreadsMessageAndDeckThreadWireParity(t *testing.T) {
	t.Parallel()

	msgBefore := map[string]any{"message_id": int64(5913), "thread_id": int64(42)}
	msgAfter := uiMessageThreadResponse{MessageID: 5913, ThreadID: 42}
	assertSameJSONValue(t, "message_thread", msgBefore, msgAfter)
	if b, a := wireBytes(t, msgBefore), wireBytes(t, msgAfter); b != a {
		t.Errorf("message_thread wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}

	deckBefore := map[string]any{"deck_id": int64(99), "thread_id": int64(17)}
	deckAfter := uiDeckThreadResponse{DeckID: 99, ThreadID: 17}
	assertSameJSONValue(t, "deck_thread", deckBefore, deckAfter)
	if b, a := wireBytes(t, deckBefore), wireBytes(t, deckAfter); b != a {
		t.Errorf("deck_thread wire bytes mismatch:\nbefore: %s\n after: %s", b, a)
	}
}

func TestSrvThreadsRenameWireParity(t *testing.T) {
	t.Parallel()

	sysID := int64(777)
	cases := []struct {
		name  string
		old   string
		new   string
		goal  string
		sysID *int64
	}{
		{"unchanged_empty_goal", "Old", "Old", "", nil},
		{"renamed_with_html_chars", "A < B & C", "D & E < F", "Goal <1> & 2", &sysID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			beforeResp := map[string]any{
				"goal":    tc.goal,
				"id":      int64(51),
				"renamed": tc.sysID != nil,
				"state":   "open",
				"subject": tc.new,
			}
			if tc.sysID != nil {
				beforeResp["system_message_id"] = *tc.sysID
			}
			afterResp := threadRenameResponse{
				Goal:            tc.goal,
				ID:              51,
				Renamed:         tc.sysID != nil,
				State:           "open",
				Subject:         tc.new,
				SystemMessageID: tc.sysID,
			}
			assertSameJSONValue(t, tc.name, beforeResp, afterResp)
			if b, a := wireBytes(t, beforeResp), wireBytes(t, afterResp); b != a {
				t.Errorf("%s: response bytes mismatch:\nbefore: %s\n after: %s", tc.name, b, a)
			}

			beforeEvt, err := json.Marshal(map[string]any{"old": tc.old, "new": tc.new})
			if err != nil {
				t.Fatal(err)
			}
			afterEvt, err := json.Marshal(threadRenameEventData{New: tc.new, Old: tc.old})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(beforeEvt, afterEvt) {
				t.Errorf("%s: event bytes mismatch:\nbefore: %s\n after: %s", tc.name, beforeEvt, afterEvt)
			}
		})
	}
}
