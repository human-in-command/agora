package httpapi

import (
	"strings"
	"time"

	"agora/server/internal/domain"
)

func blockToJSON(b domain.Block) map[string]any {
	blockText := ""
	if b.Type == "file" {
		if b.Caption != nil {
			blockText = *b.Caption
		}
	} else if b.Content != nil {
		blockText = *b.Content
	}
	remarks := make([]map[string]any, 0, len(b.Remarks))
	for _, rm := range b.Remarks {
		remarks = append(remarks, remarkToJSONWithBlockContext(rm, b.Version, blockText))
	}
	openProposalIDs := make([]int64, 0, len(b.OpenProposals))
	for _, p := range b.OpenProposals {
		openProposalIDs = append(openProposalIDs, p.ID)
	}
	var attObj any
	if b.Attachment != nil {
		attObj = map[string]any{
			"id":      b.Attachment.ID,
			"name":    b.Attachment.Name,
			"type":    resolveAttachmentContentType(b.Attachment.Name, b.Attachment.ContentType, nil),
			"size":    b.Attachment.SizeBytes,
			"deleted": b.Attachment.Deleted,
		}
	} else if b.AttachmentID != nil {
		attObj = map[string]any{
			"id":      *b.AttachmentID,
			"name":    "",
			"type":    "application/octet-stream",
			"size":    0,
			"deleted": true,
		}
	}
	var (
		sectionTitle any
		sectionDesc  any
	)
	if b.Type == "section" && b.Content != nil {
		t, d := domain.SplitSectionContent(*b.Content)
		if clean := strings.TrimSpace(strings.TrimLeft(t, "#")); clean != "" {
			t = clean
		}
		sectionTitle = t
		if d != nil {
			sectionDesc = *d
		}
	}
	owner := b.Owner
	if owner.Name == "" {
		owner = b.Author
	}
	updatedBy := b.UpdatedByActor
	if updatedBy.Name == "" {
		updatedBy = b.Author
	}
	status := b.Status
	if !domain.IsBlockDecided(status) {
		status = domain.UndecidedBlockStatus(b.Choices)
	}
	return map[string]any{
		"id":             b.ID,
		"document_id":    b.DeckID,
		"deck_id":        b.DeckID,
		"thread_id":      b.ThreadID,
		"position":       b.Position,
		"round":          b.Round,
		"type":           b.Type,
		"content":        b.Content,
		"heading":        sectionTitle,
		"title":          sectionTitle,
		"description":    sectionDesc,
		"attachment":     attObj,
		"caption":        b.Caption,
		"section":        b.SectionID,
		"status":         status,
		"choices":        deckChoicesToJSON(b.Choices),
		"heading_only":   domain.HeadingOnly(b),
		"beside":         b.Beside,
		"panel":          b.PanelID,
		"version":        b.Version,
		"author":         actorIdentityToJSON(b.Author),
		"owner":          actorIdentityToJSON(owner),
		"modified_by":    actorIdentityToJSON(updatedBy),
		"created_at":     b.CreatedAt.UTC().Format(time.RFC3339Nano),
		"modified_at":    b.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"archived":       b.ArchivedAt != nil,
		"archived_at":    formatTimePtr(b.ArchivedAt),
		"remarks":        remarks,
		"open_proposals": openProposalIDs,
		"secret_like":    []any{},
	}
}
