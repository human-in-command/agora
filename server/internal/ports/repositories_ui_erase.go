package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// EraseDocumentParams carries the inputs to permanently erase a document and its backing deck.
type EraseDocumentParams struct {
	Thread       domain.ThreadSummary
	DocID        int64
	HumanAgentID int64
	Signer       string
	Reason       string
	Now          time.Time
}

// ErasedAttachedNotice identifies a system notice posted in an attached thread on document erase.
type ErasedAttachedNotice struct {
	ThreadID  int64
	MessageID int64
}

// EraseDocumentResult summarizes an erased document and any attached-thread notices.
type EraseDocumentResult struct {
	Title           string
	AttachedNotices []ErasedAttachedNotice
}

// EraseAttachmentRow holds attachment metadata needed before removing its object blob.
type EraseAttachmentRow struct {
	Name      string
	ObjectKey string
	MessageID *int64
	SHA256Hex string
}

// MarkAttachmentErasedParams carries the inputs to archive an attachment row and erase its carrier message.
type MarkAttachmentErasedParams struct {
	ThreadID     int64
	AttachmentID int64
	MessageID    *int64
	Signer       string
	Reason       string
	Now          time.Time
}

// EraseMessageParams carries the inputs to permanently erase a thread message.
type EraseMessageParams struct {
	ThreadID  int64
	MessageID int64
	Signer    string
	Reason    string
	Now       time.Time
}

// EraseMessageResult summarizes the persisted state of an erased message.
type EraseMessageResult struct {
	ID             int64
	ThreadID       int64
	Kind           string
	ReplyTo        *int64
	CreatedAt      time.Time
	DeletedAt      *time.Time
	DeletedBy      *string
	DeletedReason  *string
	Hidden         bool
	HiddenAt       *time.Time
	HiddenBy       *string
	AlreadyDeleted bool
}

// UIEraseRepository defines persistence operations for permanent UI content erasure.
type UIEraseRepository interface {
	FindParticipatingHumanForErase(ctx context.Context, threadID, userID int64) (agentID int64, signer string, err error)
	EraseDocumentTx(ctx context.Context, p EraseDocumentParams) (EraseDocumentResult, error)
	LoadAttachmentForErase(ctx context.Context, threadID, attachmentID int64) (EraseAttachmentRow, error)
	MarkAttachmentErasedTx(ctx context.Context, p MarkAttachmentErasedParams) error
	EraseMessageTx(ctx context.Context, p EraseMessageParams) (EraseMessageResult, error)
}
