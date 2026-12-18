package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// goldenBlock is the block of the golden cases: a decided text block at version 2.
func goldenBlock() domain.Block {
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	return domain.Block{
		ID: 30, DeckID: 10, ThreadID: 20, Position: 3, Round: 1, Version: 2,
		Type: "text", Content: strPtr("Hello *world*"), Status: strPtr("kept"),
		Author:    domain.ActorIdentity{AgentID: 1, Name: "agent-a", Machine: "m1", AgentType: "claude", SessionCode: "s1", SessionRole: "dev"},
		CreatedAt: ts, UpdatedAt: ts,
	}
}

// TestBlockJSONWireShape pins the block object on the wire: keys, null versus
// absent fields, and the attachment and section variants. The expected strings
// were produced by the map-based encoder before the block became a typed struct.
func TestBlockJSONWireShape(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	withSection := func(content string) domain.Block {
		b := goldenBlock()
		b.Type, b.Content, b.Status = "section", strPtr(content), nil
		return b
	}
	attachment := func(withRow bool) domain.Block {
		b := goldenBlock()
		b.Type, b.Content, b.Status = "file", nil, nil
		if withRow {
			b.Caption = strPtr("legende")
			b.AttachmentID = goldenI64(5)
			b.Attachment = &domain.BlockAttachment{ID: 5, Name: "photo.png", SizeBytes: 1234}
		} else {
			b.AttachmentID = goldenI64(7)
		}
		return b
	}
	undecided := goldenBlock()
	undecided.Status, undecided.Choices = nil, nil
	undecided.Beside, undecided.PanelID, undecided.SectionID = boolPtrGolden(true), goldenI64(29), goldenI64(11)
	undecided.ArchivedAt = &ts
	undecided.OpenProposals = []domain.BlockProposal{{ID: 9}}
	noContent := goldenBlock()
	noContent.Content = nil
	noContent.Author, noContent.Owner = domain.ActorIdentity{}, domain.ActorIdentity{}

	previous := func(verdict *blockPreviousVerdictResponse, prevContent *string) blockResponse {
		b := blockToJSON(goldenBlock())
		b.PreviousVerdict = verdict
		b.PreviousContent = prevContent
		return b
	}

	cases := map[string]blockResponse{
		"text_kept":                   blockToJSON(goldenBlock()),
		"text_with_previous":          previous(&blockPreviousVerdictResponse{Status: "kept", Version: 1}, strPtr("Old text")),
		"text_empty_previous_content": previous(nil, strPtr("")),
		"section_desc":                blockToJSON(withSection("## Titre\nDescription ligne")),
		"section_nodesc":              blockToJSON(withSection("Titre seul")),
		"attachment_present":          blockToJSON(attachment(true)),
		"attachment_missing":          blockToJSON(attachment(false)),
		"undecided_archived":          blockToJSON(undecided),
		"nil_content_no_actor":        blockToJSON(noContent),
	}
	want := map[string]string{
		"text_kept":                   "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":\"Hello *world*\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":\"kept\",\"thread_id\":20,\"title\":null,\"type\":\"text\",\"version\":2}",
		"text_with_previous":          "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":\"Hello *world*\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"previous_content\":\"Old text\",\"previous_verdict\":{\"status\":\"kept\",\"version\":1},\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":\"kept\",\"thread_id\":20,\"title\":null,\"type\":\"text\",\"version\":2}",
		"text_empty_previous_content": "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":\"Hello *world*\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"previous_content\":\"\",\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":\"kept\",\"thread_id\":20,\"title\":null,\"type\":\"text\",\"version\":2}",
		"section_desc":                "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":\"## Titre\\nDescription ligne\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":\"Description ligne\",\"document_id\":10,\"heading\":\"Titre\",\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":null,\"thread_id\":20,\"title\":\"Titre\",\"type\":\"section\",\"version\":2}",
		"section_nodesc":              "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":\"Titre seul\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":\"Titre seul\",\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":null,\"thread_id\":20,\"title\":\"Titre seul\",\"type\":\"section\",\"version\":2}",
		"attachment_present":          "{\"archived\":false,\"archived_at\":null,\"attachment\":{\"deleted\":false,\"id\":5,\"name\":\"photo.png\",\"size\":1234,\"type\":\"image/png\"},\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":\"legende\",\"choices\":[],\"content\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":null,\"thread_id\":20,\"title\":null,\"type\":\"file\",\"version\":2}",
		"attachment_missing":          "{\"archived\":false,\"archived_at\":null,\"attachment\":{\"deleted\":true,\"id\":7,\"name\":\"\",\"size\":0,\"type\":\"application/octet-stream\"},\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":null,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":null,\"thread_id\":20,\"title\":null,\"type\":\"file\",\"version\":2}",
		"undecided_archived":          "{\"archived\":true,\"archived_at\":\"2026-12-01T10:00:00Z\",\"attachment\":null,\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"beside\":true,\"caption\":null,\"choices\":[],\"content\":\"Hello *world*\",\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"open_proposals\":[9],\"owner\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"s1\",\"session_id\":null,\"session_role\":\"dev\"},\"panel\":29,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":11,\"status\":null,\"thread_id\":20,\"title\":null,\"type\":\"text\",\"version\":2}",
		"nil_content_no_actor":        "{\"archived\":false,\"archived_at\":null,\"attachment\":null,\"author\":{\"agent_type\":\"\",\"handle\":\"\",\"machine\":\"\",\"name\":\"\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"beside\":null,\"caption\":null,\"choices\":[],\"content\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"deck_id\":10,\"description\":null,\"document_id\":10,\"heading\":null,\"heading_only\":false,\"id\":30,\"modified_at\":\"2026-12-01T10:00:00Z\",\"modified_by\":{\"agent_type\":\"\",\"handle\":\"\",\"machine\":\"\",\"name\":\"\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"open_proposals\":[],\"owner\":{\"agent_type\":\"\",\"handle\":\"\",\"machine\":\"\",\"name\":\"\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"panel\":null,\"position\":3,\"remarks\":[],\"round\":1,\"secret_like\":[],\"section\":null,\"status\":\"kept\",\"thread_id\":20,\"title\":null,\"type\":\"text\",\"version\":2}",
	}
	for name, b := range cases {
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != want[name] {
			t.Errorf("%s: block JSON changed\n got: %s\nwant: %s", name, raw, want[name])
		}
	}
}

func boolPtrGolden(v bool) *bool { return &v }

func goldenI64(v int64) *int64 { return &v }
