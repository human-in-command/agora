package ports

import (
	"context"
	"time"
)

// UIDocumentActionsRepository persists UI document inbox actions (file, unfile,
// reset to new, and visit tracking) on decks and deck_reads.
type UIDocumentActionsRepository interface {
	IsDeckVisibleInThread(ctx context.Context, userID, deckID, threadID int64) (bool, error)
	GetDeckReadFiledAt(ctx context.Context, userID, deckID int64) (*time.Time, error)
	UpsertDeckReadMarker(ctx context.Context, userID, deckID int64, seenAt time.Time) error
	SeedDeckReadRow(ctx context.Context, userID, deckID int64, seenAt time.Time) error
	UpdateDeckReadFiled(ctx context.Context, userID, deckID int64, filedAt time.Time, signalledAt *time.Time) error
	MarkHumanDeckReviewed(ctx context.Context, deckID int64, reviewedAt time.Time) error
	UpdateDeckReadTakenOut(ctx context.Context, userID, deckID int64, dismissedAt time.Time, resetToNew bool) error
	UpdateDeckReadOpened(ctx context.Context, userID, deckID int64, openedAt time.Time, clearFiled bool) error
}
