package httpapi

import (
	"encoding/json"
	"testing"
	"time"
)

// TestThreadDecisionJSONWireShape pins the decision objects and the list
// envelope on the wire. The expected strings were produced by the map-based
// encoder before the decision became a typed struct.
func TestThreadDecisionJSONWireShape(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 123000000, time.UTC)
	s := func(v string) *string { return &v }
	mid := int64(42)
	row := func(id int64, kind, text string, human bool, m *int64, an, am *string, code string, sn, sm *string) threadDecisionRow {
		return threadDecisionRow{ID: id, ThreadID: 7, Kind: kind, Text: text, SaidByHuman: human, MessageID: m, CreatedAt: at, AuthorName: an, AuthorMachine: am, SessionCode: code, SaidByName: sn, SaidByMachine: sm}
	}
	full := threadDecisionToJSON(row(1, "decision", "Ship it", true, &mid, s("agent-a"), s("m1"), "k3", s("louis"), s("laptop")))
	cursor := "1"
	cases := map[string]any{
		"full":       full,
		"no_session": threadDecisionToJSON(row(2, "rule", "Be brief", false, nil, s("agent-a"), s("m1"), "", nil, nil)),
		"no_machine": threadDecisionToJSON(row(3, "decision", "x", false, nil, s("agent-a"), nil, "k3", s("louis"), nil)),
		"anonymous":  threadDecisionToJSON(row(4, "decision", "y", true, nil, nil, nil, "", s(""), nil)),
		"envelope":   threadDecisionListResponse{HasMore: true, Items: []threadDecisionResponse{full}, NextCursor: &cursor, Total: 1},
		"empty":      threadDecisionListResponse{Items: []threadDecisionResponse{}},
	}
	want := map[string]string{
		"full":       "{\"author\":\"agent-a@m1#k3\",\"created_at\":\"2026-12-01T10:00:00.123Z\",\"id\":1,\"kind\":\"decision\",\"message_id\":42,\"said_by\":{\"handle\":\"louis@laptop\",\"machine\":\"laptop\",\"name\":\"louis\"},\"said_by_human\":true,\"text\":\"Ship it\",\"thread_id\":7}",
		"no_session": "{\"author\":\"agent-a@m1\",\"created_at\":\"2026-12-01T10:00:00.123Z\",\"id\":2,\"kind\":\"rule\",\"message_id\":null,\"said_by\":null,\"said_by_human\":false,\"text\":\"Be brief\",\"thread_id\":7}",
		"no_machine": "{\"author\":\"agent-a\",\"created_at\":\"2026-12-01T10:00:00.123Z\",\"id\":3,\"kind\":\"decision\",\"message_id\":null,\"said_by\":{\"name\":\"louis\"},\"said_by_human\":false,\"text\":\"x\",\"thread_id\":7}",
		"anonymous":  "{\"author\":null,\"created_at\":\"2026-12-01T10:00:00.123Z\",\"id\":4,\"kind\":\"decision\",\"message_id\":null,\"said_by\":null,\"said_by_human\":true,\"text\":\"y\",\"thread_id\":7}",
		"envelope":   "{\"has_more\":true,\"items\":[{\"author\":\"agent-a@m1#k3\",\"created_at\":\"2026-12-01T10:00:00.123Z\",\"id\":1,\"kind\":\"decision\",\"message_id\":42,\"said_by\":{\"handle\":\"louis@laptop\",\"machine\":\"laptop\",\"name\":\"louis\"},\"said_by_human\":true,\"text\":\"Ship it\",\"thread_id\":7}],\"next_cursor\":\"1\",\"total\":1}",
		"empty":      "{\"has_more\":false,\"items\":[],\"next_cursor\":null,\"total\":0}",
	}
	for name, v := range cases {
		got, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != want[name] {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want[name])
		}
	}
}
