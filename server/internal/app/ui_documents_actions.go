package app

import (
	"context"
	"encoding/json"
	"time"

	"odea/server/internal/domain"
)

// UIDeckSystemMessage holds the pre-built review-exit system message payload
// emitted when filing a human-audience deck in an open thread.
type UIDeckSystemMessage struct {
	Thread        domain.ThreadSummary
	CausedByAgent int64
	Content       string
	EventData     json.RawMessage
}

// UIFileDocumentItem describes a single deck to file for a user.
type UIFileDocumentItem struct {
	DeckID             int64
	ThreadID           int64
	AlreadyFiled       bool
	NotifyImmediate    bool
	RecordNotification bool
	SystemMessage      *UIDeckSystemMessage
}

// UIFileDocumentNotification records a post-commit wakeup/end-of-review target.
type UIFileDocumentNotification struct {
	ThreadID int64
	DeckID   int64
	MsgID    int64
}

// FileUIDocumentsInput is the input to ContentService.FileUIDocuments.
type FileUIDocumentsInput struct {
	UserID int64
	Now    time.Time
	Items  []UIFileDocumentItem
}

// FileUIDocumentsResult reports which decks were filed, already filed, and notified.
type FileUIDocumentsResult struct {
	Filed         []int64
	Already       []int64
	Notifications []UIFileDocumentNotification
}

// UITakeOutDocumentItem describes a single deck to unfile or reset to new.
type UITakeOutDocumentItem struct {
	DeckID int64
	State  string
}

// TakeOutUIDocumentsInput is the input to ContentService.TakeOutUIDocuments.
type TakeOutUIDocumentsInput struct {
	UserID     int64
	Now        time.Time
	ResetToNew bool
	Items      []UITakeOutDocumentItem
}

// TakeOutUIDocumentsResult reports which decks were updated or already in the target state.
type TakeOutUIDocumentsResult struct {
	Done    []int64
	Already []int64
}

// FileUIDocuments marks the given decks as filed for the user inside a single transaction.
func (s *ContentService) FileUIDocuments(ctx context.Context, in FileUIDocumentsInput) (FileUIDocumentsResult, error) {
	res := FileUIDocumentsResult{
		Filed:         []int64{},
		Already:       []int64{},
		Notifications: []UIFileDocumentNotification{},
	}
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, item := range in.Items {
			if item.AlreadyFiled {
				res.Already = append(res.Already, item.DeckID)
				continue
			}
			notif, err := s.fileSingleUIDocument(txCtx, in.UserID, item, in.Now)
			if err != nil {
				return err
			}
			if notif != nil {
				res.Notifications = append(res.Notifications, *notif)
			}
			res.Filed = append(res.Filed, item.DeckID)
		}
		return nil
	})
	if err != nil {
		return FileUIDocumentsResult{}, err
	}
	return res, nil
}

func (s *ContentService) fileSingleUIDocument(
	ctx context.Context,
	userID int64,
	item UIFileDocumentItem,
	now time.Time,
) (*UIFileDocumentNotification, error) {
	if err := s.repo.UpsertDeckReadMarker(ctx, userID, item.DeckID, now); err != nil {
		return nil, err
	}
	var signalledAt *time.Time
	if item.NotifyImmediate {
		signalledAt = &now
	}
	if err := s.repo.UpdateDeckReadFiled(ctx, userID, item.DeckID, now, signalledAt); err != nil {
		return nil, err
	}
	if err := s.repo.MarkHumanDeckReviewed(ctx, item.DeckID, now); err != nil {
		return nil, err
	}
	var msgID int64
	if item.SystemMessage != nil {
		sm := item.SystemMessage
		mid, err := s.repo.AppendThreadSystemMessage(
			ctx,
			sm.Thread,
			&sm.CausedByAgent,
			nil,
			sm.Content,
			"document",
			sm.EventData,
			now,
		)
		if err != nil {
			return nil, err
		}
		msgID = mid
	}
	if item.RecordNotification || item.SystemMessage != nil {
		return &UIFileDocumentNotification{
			ThreadID: item.ThreadID,
			DeckID:   item.DeckID,
			MsgID:    msgID,
		}, nil
	}
	return nil, nil
}

// TakeOutUIDocuments unfiles decks or resets them to new inside a single transaction.
func (s *ContentService) TakeOutUIDocuments(ctx context.Context, in TakeOutUIDocumentsInput) (TakeOutUIDocumentsResult, error) {
	res := TakeOutUIDocumentsResult{
		Done:    []int64{},
		Already: []int64{},
	}
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, item := range in.Items {
			if (!in.ResetToNew && item.State != "filed") || (in.ResetToNew && item.State == "new") {
				res.Already = append(res.Already, item.DeckID)
				continue
			}
			if err := s.repo.SeedDeckReadRow(txCtx, in.UserID, item.DeckID, in.Now); err != nil {
				return err
			}
			if err := s.repo.UpdateDeckReadTakenOut(txCtx, in.UserID, item.DeckID, in.Now, in.ResetToNew); err != nil {
				return err
			}
			res.Done = append(res.Done, item.DeckID)
		}
		return nil
	})
	if err != nil {
		return TakeOutUIDocumentsResult{}, err
	}
	return res, nil
}

// IsDeckVisibleInThread reports whether deckID is attached to threadID and visible to userID.
func (s *ContentService) IsDeckVisibleInThread(ctx context.Context, userID, deckID, threadID int64) (bool, error) {
	if userID <= 0 || deckID <= 0 || threadID <= 0 {
		return false, nil
	}
	return s.repo.IsDeckVisibleInThread(ctx, userID, deckID, threadID)
}

// RecordUIDeckVisit updates read/opened markers for a deck visit and returns
// whether a previously filed deck came back because of unread news.
func (s *ContentService) RecordUIDeckVisit(ctx context.Context, userID, deckID int64, hasNews bool, now time.Time) (bool, error) {
	var cameBack bool
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		filedAt, err := s.repo.GetDeckReadFiledAt(txCtx, userID, deckID)
		if err != nil {
			return err
		}
		cameBack = filedAt != nil && hasNews
		if err := s.repo.UpsertDeckReadMarker(txCtx, userID, deckID, now); err != nil {
			return err
		}
		return s.repo.UpdateDeckReadOpened(txCtx, userID, deckID, now, cameBack)
	})
	if err != nil {
		return false, err
	}
	return cameBack, nil
}
