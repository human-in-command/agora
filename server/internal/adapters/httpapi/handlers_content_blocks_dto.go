package httpapi

import (
	"strings"
	"time"

	"agora/server/internal/domain"
)

// blockResponse is the block wire shape, shared by the deck, the block
// handlers and the UI. Fields are declared in the order of their JSON names,
// which is the order encoding/json gave the former map (keys sorted).
// previous_content and previous_verdict are set afterwards by
// enrichBlocksWithPreviousVerdicts, and only when a superseded version exists.
type blockResponse struct {
	Archived        bool                          `json:"archived"`
	ArchivedAt      *string                       `json:"archived_at"`
	Attachment      *blockAttachmentResponse      `json:"attachment"`
	Author          map[string]any                `json:"author"`
	Beside          *bool                         `json:"beside"`
	Caption         *string                       `json:"caption"`
	Choices         []deckChoiceResponse          `json:"choices"`
	Content         *string                       `json:"content"`
	CreatedAt       string                        `json:"created_at"`
	DeckID          int64                         `json:"deck_id"`
	Description     *string                       `json:"description"`
	DocumentID      int64                         `json:"document_id"`
	Heading         *string                       `json:"heading"`
	HeadingOnly     bool                          `json:"heading_only"`
	ID              int64                         `json:"id"`
	ModifiedAt      string                        `json:"modified_at"`
	ModifiedBy      map[string]any                `json:"modified_by"`
	OpenProposals   []int64                       `json:"open_proposals"`
	Owner           map[string]any                `json:"owner"`
	Panel           *int64                        `json:"panel"`
	Position        int                           `json:"position"`
	PreviousContent *string                       `json:"previous_content,omitempty"`
	PreviousVerdict *blockPreviousVerdictResponse `json:"previous_verdict,omitempty"`
	Remarks         []map[string]any              `json:"remarks"`
	Round           int                           `json:"round"`
	SecretLike      []any                         `json:"secret_like"`
	Section         *int64                        `json:"section"`
	Status          *string                       `json:"status"`
	ThreadID        int64                         `json:"thread_id"`
	Title           *string                       `json:"title"`
	Type            string                        `json:"type"`
	Version         int                           `json:"version"`
}

// blockAttachmentResponse is the attachment object of a block. A block whose
// attachment row is gone keeps the id with a deleted placeholder.
type blockAttachmentResponse struct {
	Deleted bool   `json:"deleted"`
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Type    string `json:"type"`
}

// blockPreviousVerdictResponse is the verdict a superseded version carried,
// surfaced while the current version is still undecided.
type blockPreviousVerdictResponse struct {
	Status  string `json:"status"`
	Version int    `json:"version"`
}

func blockToJSON(b domain.Block) blockResponse {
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
	var attachment *blockAttachmentResponse
	if b.Attachment != nil {
		attachment = &blockAttachmentResponse{
			ID:      b.Attachment.ID,
			Name:    b.Attachment.Name,
			Type:    resolveAttachmentContentType(b.Attachment.Name, b.Attachment.ContentType, nil),
			Size:    b.Attachment.SizeBytes,
			Deleted: b.Attachment.Deleted,
		}
	} else if b.AttachmentID != nil {
		attachment = &blockAttachmentResponse{
			ID:      *b.AttachmentID,
			Name:    "",
			Type:    "application/octet-stream",
			Size:    0,
			Deleted: true,
		}
	}
	var sectionTitle, sectionDesc *string
	if b.Type == "section" && b.Content != nil {
		t, d := domain.SplitSectionContent(*b.Content)
		if clean := strings.TrimSpace(strings.TrimLeft(t, "#")); clean != "" {
			t = clean
		}
		sectionTitle = &t
		sectionDesc = d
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
	var archivedAt *string
	if b.ArchivedAt != nil {
		s := b.ArchivedAt.UTC().Format(time.RFC3339Nano)
		archivedAt = &s
	}
	return blockResponse{
		ID:            b.ID,
		DocumentID:    b.DeckID,
		DeckID:        b.DeckID,
		ThreadID:      b.ThreadID,
		Position:      b.Position,
		Round:         b.Round,
		Type:          b.Type,
		Content:       b.Content,
		Heading:       sectionTitle,
		Title:         sectionTitle,
		Description:   sectionDesc,
		Attachment:    attachment,
		Caption:       b.Caption,
		Section:       b.SectionID,
		Status:        status,
		Choices:       deckChoicesToJSON(b.Choices),
		HeadingOnly:   domain.HeadingOnly(b),
		Beside:        b.Beside,
		Panel:         b.PanelID,
		Version:       b.Version,
		Author:        actorIdentityToJSON(b.Author),
		Owner:         actorIdentityToJSON(owner),
		ModifiedBy:    actorIdentityToJSON(updatedBy),
		CreatedAt:     b.CreatedAt.UTC().Format(time.RFC3339Nano),
		ModifiedAt:    b.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Archived:      b.ArchivedAt != nil,
		ArchivedAt:    archivedAt,
		Remarks:       remarks,
		OpenProposals: openProposalIDs,
		SecretLike:    []any{},
	}
}
