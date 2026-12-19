package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// Document deposit, replacement and reading.

// --- Input / Result DTOs ---

// DepositDocumentInput carries parameters for creating a Markdown document.
type DepositDocumentInput struct {
	Title    string
	Content  string
	Audience string
	Display  string
	Pinned   bool
}

// ReplaceDocumentInput carries parameters for depositing a new document version.
type ReplaceDocumentInput struct {
	Title   *string
	Content string
	Pinned  *bool
}

// ReplaceDocumentResult returns the updated document and whether it changed.
type ReplaceDocumentResult struct {
	Document  domain.Document
	Unchanged bool
	MessageID *int64
}

// DocumentSystemEvent describes the system message that records a document
// gesture, passed next to the write it documents so both share one transaction.
type DocumentSystemEvent struct {
	CausedByAgent int64
	Content       string
	EventData     json.RawMessage
	Now           time.Time
}

func marshalEventDataMap(m map[string]any) (json.RawMessage, error) {
	if m == nil {
		return nil, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("marshal system message event_data: %w", err)
	}
	return json.RawMessage(b), nil
}

// ArchiveDocument sets or clears the archive markers of a document and records the
// matching system message in the same transaction. A nil archivedAt restores it.
func (s *ContentService) ArchiveDocument(
	ctx context.Context,
	threadID, docID int64,
	archivedAt *time.Time,
	archivedBy *string,
	msg DocumentSystemEvent,
) (int64, error) {
	var msgID int64
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.SetDocumentArchived(txCtx, threadID, docID, archivedAt, archivedBy); err != nil {
			return err
		}
		thread, err := s.repo.GetThreadSummary(txCtx, threadID)
		if err != nil {
			return err
		}
		causedByAgent := msg.CausedByAgent
		id, err := s.repo.AppendThreadSystemMessage(txCtx, thread, &causedByAgent, nil, msg.Content, "document", msg.EventData, msg.Now)
		if err != nil {
			return err
		}
		msgID = id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return msgID, nil
}

// PinDocument pins or unpins the deck backing a document, on the deck and on its
// link to one thread. Both rows move in one transaction, and a failure is reported
// rather than swallowed: an error never answers a success.
func (s *ContentService) PinDocument(ctx context.Context, deckID, threadID int64, pinnedAt *time.Time, pinnedBy *string) error {
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.SetDeckPinnedForThread(txCtx, deckID, threadID, pinnedAt, pinnedBy)
	})
}

// DepositDocument creates a new Markdown document (v1) in threadID.
func (s *ContentService) DepositDocument(ctx context.Context, actor domain.Actor, threadID int64, in DepositDocumentInput) (domain.Document, error) {
	thread, err := s.requireThreadWritableSession(ctx, actor, threadID)
	if err != nil {
		return domain.Document{}, err
	}
	title, ref := domain.ValidateDocumentTitle(in.Title)
	if ref != nil {
		return domain.Document{}, ref
	}
	content, ref := domain.ValidateDocumentContent(in.Content)
	if ref != nil {
		return domain.Document{}, ref
	}
	audience, ref := domain.NormalizeAudience(in.Audience)
	if ref != nil {
		return domain.Document{}, ref
	}

	now := s.clock.Now().UTC()
	sessID := actor.SessionID
	agentID := actor.AgentID

	var doc domain.Document
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		created, err := s.repo.CreateDocument(txCtx, domain.Document{
			ThreadID:       threadID,
			Title:          title,
			Content:        content,
			CreatedBy:      agentID,
			CreatedSession: &sessID,
			Audience:       audience,
		}, in.Pinned, actor.Handle(), now)
		if err != nil {
			return err
		}
		ev := "document"
		docID := created.ID
		msgText := fmt.Sprintf("Document %q deposited by %s", title, actor.Handle())
		if _, err := s.repo.AppendThreadMessage(
			txCtx, thread, "system", nil, nil, &agentID, &sessID, msgText, &docID, &ev, now,
		); err != nil {
			return err
		}
		doc = created
		return nil
	})
	if err != nil {
		return domain.Document{}, err
	}
	return doc, nil
}

// ReplaceDocumentVersion creates the next version of an existing document.
func (s *ContentService) ReplaceDocumentVersion(ctx context.Context, actor domain.Actor, threadID, docID int64, in ReplaceDocumentInput) (ReplaceDocumentResult, error) {
	thread, err := s.requireThreadWritableSession(ctx, actor, threadID)
	if err != nil {
		return ReplaceDocumentResult{}, err
	}
	content, ref := domain.ValidateDocumentContent(in.Content)
	if ref != nil {
		return ReplaceDocumentResult{}, ref
	}
	var nextTitle string
	if in.Title != nil {
		t, ref := domain.ValidateDocumentTitle(*in.Title)
		if ref != nil {
			return ReplaceDocumentResult{}, ref
		}
		nextTitle = t
	}

	now := s.clock.Now().UTC()
	sessID := actor.SessionID
	agentID := actor.AgentID

	var res ReplaceDocumentResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		cur, err := s.replaceDocumentCurrent(txCtx, actor, threadID, docID, in)
		if err != nil {
			return err
		}
		title := cur.Title
		if nextTitle != "" {
			title = nextTitle
		}
		if title == cur.Title && content == cur.Content && in.Pinned == nil {
			res = ReplaceDocumentResult{Document: cur, Unchanged: true}
			return nil
		}
		updated, err := s.repo.UpdateDocumentVersion(txCtx, threadID, docID, title, content, in.Pinned, agentID, &sessID, actor.Handle(), now)
		if err != nil {
			return err
		}
		msgID, err := s.appendDocumentVersionMessage(txCtx, thread, actor, agentID, sessID, updated, now)
		if err != nil {
			return err
		}
		res = ReplaceDocumentResult{
			Document:  updated,
			Unchanged: false,
			MessageID: &msgID,
		}
		return nil
	})
	if err != nil {
		return ReplaceDocumentResult{}, err
	}
	return res, nil
}

// replaceDocumentCurrent loads the document to version and checks its editability.
func (s *ContentService) replaceDocumentCurrent(ctx context.Context, actor domain.Actor, threadID, docID int64, in ReplaceDocumentInput) (domain.Document, error) {
	cur, err := s.repo.GetDocument(ctx, threadID, docID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID and thread ID.")
		}
		return domain.Document{}, err
	}
	if cur.DeckID != nil {
		if err := s.checkDeckEditableInThreadTx(ctx, actor, threadID, *cur.DeckID, in.Pinned != nil); err != nil {
			return domain.Document{}, err
		}
	} else if err := s.CanEditDeck(ctx, actor, cur.CreatedBy); err != nil {
		return domain.Document{}, err
	}
	if cur.ArchivedAt != nil {
		return domain.Document{}, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot version an archived document.",
			"Restore the document before publishing a new version.",
		)
	}
	return cur, nil
}

// appendDocumentVersionMessage records the system line of a published version.
func (s *ContentService) appendDocumentVersionMessage(ctx context.Context, thread domain.ThreadSummary, actor domain.Actor, agentID, sessID int64, updated domain.Document, now time.Time) (int64, error) {
	ev := "document"
	dID := updated.ID
	msgText := fmt.Sprintf("%s updated %q (v%d)", actor.Handle(), updated.Title, updated.Version)
	return s.repo.AppendThreadMessage(
		ctx, thread, "system", nil, nil, &agentID, &sessID, msgText, &dID, &ev, now,
	)
}

// ListDocuments returns all visible documents in threadID.
func (s *ContentService) ListDocuments(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Document, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListDocuments(ctx, threadID, includeArchived, clampLimit(limit))
}

// GetDocument returns a single document with its full Markdown content.
func (s *ContentService) GetDocument(ctx context.Context, actor domain.Actor, threadID, docID int64) (domain.Document, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Document{}, err
	}
	doc, err := s.repo.GetDocument(ctx, threadID, docID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
		}
		return domain.Document{}, err
	}
	return doc, nil
}
