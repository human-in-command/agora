package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

// docLifecycleTx counts the transactions a document gesture opens.
type docLifecycleTx struct{ calls int }

func (tx *docLifecycleTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	tx.calls++
	return fn(ctx)
}

func (tx *docLifecycleTx) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(context.Context) error) error {
	tx.calls++
	return fn(ctx)
}

type docLifecycleRepo struct {
	ports.ContentRepository

	archiveCalls int
	archiveAt    *time.Time
	archiveErr   error

	messageCalls int
	messageErr   error
	nextMsgID    int64

	pinCalls int
	pinAt    *time.Time
	pinBy    *string
	pinErr   error
}

func (r *docLifecycleRepo) SetDocumentArchived(_ context.Context, _, _ int64, archivedAt *time.Time, _ *string) error {
	r.archiveCalls++
	r.archiveAt = archivedAt
	return r.archiveErr
}

func (r *docLifecycleRepo) GetThreadSummary(_ context.Context, threadID int64) (domain.ThreadSummary, error) {
	return domain.ThreadSummary{ID: threadID}, nil
}

func (r *docLifecycleRepo) AppendThreadSystemMessage(_ context.Context, _ domain.ThreadSummary, _ *int64, _ *int64, _ string, _ string, _ json.RawMessage, _ time.Time) (int64, error) {
	r.messageCalls++
	return r.nextMsgID, r.messageErr
}

func (r *docLifecycleRepo) SetDeckPinnedForThread(_ context.Context, _, _ int64, pinnedAt *time.Time, pinnedBy *string) error {
	r.pinCalls++
	r.pinAt = pinnedAt
	r.pinBy = pinnedBy
	return r.pinErr
}

func newDocLifecycleService(tx ports.TxManager, repo ports.ContentRepository) *ContentService {
	return NewContentService(tx, repo, nil, nil, domain.SecretKeyRing{})
}

// A pin that fails in the repository must answer an error, not a document that
// claims success: the old handler dropped both Exec errors.
func TestPinDocumentReportsRepositoryFailure(t *testing.T) {
	repoErr := errors.New("deck_threads write failed")
	repo := &docLifecycleRepo{pinErr: repoErr}
	tx := &docLifecycleTx{}
	svc := newDocLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	who := "operator"

	err := svc.PinDocument(context.Background(), 7, 3, &now, &who)

	if !errors.Is(err, repoErr) {
		t.Fatalf("PinDocument error = %v, want the repository failure %v", err, repoErr)
	}
	if tx.calls != 1 {
		t.Fatalf("PinDocument opened %d transactions, want 1", tx.calls)
	}
	if repo.pinCalls != 1 {
		t.Fatalf("SetDeckPinnedForThread called %d times, want 1", repo.pinCalls)
	}
}

// Both pin markers reach the repository unchanged, and an unpin clears them.
func TestPinDocumentPassesMarkers(t *testing.T) {
	repo := &docLifecycleRepo{}
	tx := &docLifecycleTx{}
	svc := newDocLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	who := "operator"

	if err := svc.PinDocument(context.Background(), 7, 3, &now, &who); err != nil {
		t.Fatalf("PinDocument(pin) = %v, want nil", err)
	}
	if repo.pinAt == nil || !repo.pinAt.Equal(now) || repo.pinBy == nil || *repo.pinBy != who {
		t.Fatalf("PinDocument(pin) markers = (%v, %v), want (%v, %q)", repo.pinAt, repo.pinBy, now, who)
	}

	if err := svc.PinDocument(context.Background(), 7, 3, nil, nil); err != nil {
		t.Fatalf("PinDocument(unpin) = %v, want nil", err)
	}
	if repo.pinAt != nil || repo.pinBy != nil {
		t.Fatalf("PinDocument(unpin) markers = (%v, %v), want both nil", repo.pinAt, repo.pinBy)
	}
	if tx.calls != 2 {
		t.Fatalf("PinDocument opened %d transactions for two gestures, want 2", tx.calls)
	}
}

// Archiving writes the archive markers and the system message in one transaction,
// and returns the message id the caller publishes.
func TestArchiveDocumentWritesMarkersAndMessageTogether(t *testing.T) {
	repo := &docLifecycleRepo{nextMsgID: 42}
	tx := &docLifecycleTx{}
	svc := newDocLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	who := "operator"

	msgID, err := svc.ArchiveDocument(context.Background(), 3, 9, &now, &who, DocumentSystemEvent{
		CausedByAgent: 5,
		Content:       `operator archived "Deck"`,
		EventData:     json.RawMessage(`{"archive_doc":"archiver"}`),
		Now:           now,
	})

	if err != nil {
		t.Fatalf("ArchiveDocument = %v, want nil", err)
	}
	if msgID != 42 {
		t.Fatalf("ArchiveDocument message id = %d, want 42", msgID)
	}
	if tx.calls != 1 {
		t.Fatalf("ArchiveDocument opened %d transactions, want 1", tx.calls)
	}
	if repo.archiveCalls != 1 || repo.archiveAt == nil || !repo.archiveAt.Equal(now) {
		t.Fatalf("archive writes = %d (at %v), want 1 at %v", repo.archiveCalls, repo.archiveAt, now)
	}
	if repo.messageCalls != 1 {
		t.Fatalf("system message writes = %d, want 1", repo.messageCalls)
	}
}

// A message that cannot be written must fail the whole gesture, so the caller never
// publishes a message id that does not exist.
func TestArchiveDocumentStopsWhenMessageFails(t *testing.T) {
	repoErr := errors.New("insert message failed")
	repo := &docLifecycleRepo{messageErr: repoErr}
	tx := &docLifecycleTx{}
	svc := newDocLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	who := "operator"

	msgID, err := svc.ArchiveDocument(context.Background(), 3, 9, &now, &who, DocumentSystemEvent{Now: now})

	if !errors.Is(err, repoErr) {
		t.Fatalf("ArchiveDocument error = %v, want the repository failure %v", err, repoErr)
	}
	if msgID != 0 {
		t.Fatalf("ArchiveDocument message id = %d, want 0 on failure", msgID)
	}
	if tx.calls != 1 {
		t.Fatalf("ArchiveDocument opened %d transactions, want 1", tx.calls)
	}
}
