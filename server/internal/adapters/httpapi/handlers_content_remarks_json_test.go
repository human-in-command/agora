package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// TestRemarkJSONWireShape pins the remark object on the wire, for a deck remark,
// block remarks with each anchor state, a resolved remark, and a block carrying
// one remark. The expected strings were produced by the map-based encoder
// before the remark became a typed struct.
func TestRemarkJSONWireShape(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ts2 := time.Date(2026, 12, 2, 11, 30, 0, 0, time.UTC)
	author := domain.ActorIdentity{AgentID: 1, Name: "agent-a", Machine: "m1", AgentType: "claude"}
	anchored := func(id int64, anchor string, version *int) domain.BlockRemark {
		return domain.BlockRemark{ID: id, BlockID: goldenI64(30), DeckID: 10, ThreadID: 20, Round: 1, Body: "Ancre", Author: author, At: ts, Anchor: []byte(anchor), AnchorVersion: version}
	}
	version := func(v int) *int { return &v }
	intact := anchored(41, `{"quote":"Hello"}`, version(2))
	intact.ReplyTo, intact.Round, intact.Body = goldenI64(40), 2, "Reponse"
	resolved := domain.BlockRemark{ID: 44, BlockID: goldenI64(30), DeckID: 10, ThreadID: 20, Round: 1, Body: "Resolue", Author: author, At: ts, ResolvedAt: &ts2, ResolvedBy: "louis"}

	cases := map[string]any{
		"deck_global":               remarkToJSON(domain.BlockRemark{ID: 40, DeckID: 10, ThreadID: 20, Round: 1, Body: "Une remarque", Author: author, At: ts}),
		"block_intact":              remarkToJSONWithBlockContext(intact, 2, "Hello world"),
		"block_found":               remarkToJSONWithBlockContext(anchored(42, `{"quote":"Hello"}`, version(1)), 3, "Hello world"),
		"block_modified":            remarkToJSONWithBlockContext(anchored(43, `{"quote":"Goodbye"}`, version(1)), 3, "Hello world"),
		"block_resolved":            remarkToJSONWithBlockContext(resolved, 3, "Hello world"),
		"block_noversion_anchor":    remarkToJSONWithBlockContext(domain.BlockRemark{ID: 45, BlockID: goldenI64(30), DeckID: 10, ThreadID: 20, Round: 1, Body: "Sans version", Author: author, At: ts, Anchor: []byte(`{"quote":"x"}`)}, 3, "Hello world"),
		"block_empty_anchor_object": remarkToJSONWithBlockContext(domain.BlockRemark{ID: 46, BlockID: goldenI64(30), DeckID: 10, ThreadID: 20, Round: 1, Body: "Objet vide", Author: author, At: ts, Anchor: []byte(`{}`)}, 3, "Hello world"),
		"block_with_remark": blockToJSON(domain.Block{
			ID: 30, DeckID: 10, ThreadID: 20, Position: 1, Round: 1, Version: 3, Type: "text",
			Content: strPtr("Hello world"), Status: strPtr("to_review"), Author: author, CreatedAt: ts, UpdatedAt: ts,
			Remarks: []domain.BlockRemark{{ID: 42, BlockID: goldenI64(30), DeckID: 10, ThreadID: 20, Round: 1, Body: "Ancre", Author: author, At: ts, Anchor: []byte(`{"quote":"Hello"}`), AnchorVersion: version(1)}},
		}),
	}
	want := map[string]string{
		"deck_global":               "{\"anchor\":null,\"anchor_state\":null,\"anchor_version\":null,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":null,\"block_id\":null,\"body\":\"Une remarque\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":40,\"reply_to\":null,\"resolved_at\":null,\"resolved_by\":null,\"round\":1,\"secret_like\":[]}",
		"block_intact":              "{\"anchor\":{\"quote\":\"Hello\"},\"anchor_state\":\"intact\",\"anchor_version\":2,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Reponse\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":41,\"reply_to\":40,\"resolved_at\":null,\"resolved_by\":null,\"round\":2,\"secret_like\":[]}",
		"block_found":               "{\"anchor\":{\"quote\":\"Hello\"},\"anchor_state\":\"found\",\"anchor_version\":1,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Ancre\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":42,\"reply_to\":null,\"resolved_at\":null,\"resolved_by\":null,\"round\":1,\"secret_like\":[]}",
		"block_modified":            "{\"anchor\":{\"quote\":\"Goodbye\"},\"anchor_state\":\"modified\",\"anchor_version\":1,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Ancre\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":43,\"reply_to\":null,\"resolved_at\":null,\"resolved_by\":null,\"round\":1,\"secret_like\":[]}",
		"block_resolved":            "{\"anchor\":null,\"anchor_state\":null,\"anchor_version\":null,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Resolue\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":44,\"reply_to\":null,\"resolved_at\":\"2026-12-02T11:30:00Z\",\"resolved_by\":\"louis\",\"round\":1,\"secret_like\":[]}",
		"block_noversion_anchor":    "{\"anchor\":{\"quote\":\"x\"},\"anchor_state\":\"intact\",\"anchor_version\":null,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Sans version\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":45,\"reply_to\":null,\"resolved_at\":null,\"resolved_by\":null,\"round\":1,\"secret_like\":[]}",
		"block_empty_anchor_object": "{\"anchor\":{},\"anchor_state\":\"intact\",\"anchor_version\":null,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Objet vide\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":46,\"reply_to\":null,\"resolved_at\":null,\"resolved_by\":null,\"round\":1,\"secret_like\":[]}",
		"block_with_remark":         "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":\"Hello world\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"panel\":null,\"position\":1,\"remarks\":[{\"anchor\":{\"quote\":\"Hello\"},\"anchor_state\":\"found\",\"anchor_version\":1,\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"block\":30,\"block_id\":30,\"body\":\"Ancre\",\"by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"created_at\":\"2026-12-01T10:00:00Z\",\"id\":42,\"reply_to\":null,\"resolved_at\":null,\"resolved_by\":null,\"round\":1,\"secret_like\":[]}],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":null,\"thread_id\":20,\"title\":null,\"type\":\"text\",\"version\":3}",
	}
	for name, v := range cases {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != want[name] {
			t.Errorf("%s: remark JSON changed\n got: %s\nwant: %s", name, raw, want[name])
		}
	}
}
