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

// deckLifecycleTx counts the transactions a deck gesture opens.
type deckLifecycleTx struct{ calls int }

func (tx *deckLifecycleTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	tx.calls++
	return fn(ctx)
}

func (tx *deckLifecycleTx) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(context.Context) error) error {
	tx.calls++
	return fn(ctx)
}

type deckLifecycleRepo struct {
	ports.ContentRepository

	archiveCalls int
	archiveAt    *time.Time
	archiveBy    *string
	archiveErr   error

	pinCalls int
	pinAt    *time.Time
	pinBy    *string
	pinErr   error

	messageCalls int
	messageErr   error
	nextMsgID    int64

	visitFound bool
	visitErr   error
}

func (r *deckLifecycleRepo) SetDeckArchived(_ context.Context, _ int64, archivedAt *time.Time, archivedBy *string) error {
	r.archiveCalls++
	r.archiveAt = archivedAt
	r.archiveBy = archivedBy
	return r.archiveErr
}

func (r *deckLifecycleRepo) SetDeckPinnedForThread(_ context.Context, _, _ int64, pinnedAt *time.Time, pinnedBy *string) error {
	r.pinCalls++
	r.pinAt = pinnedAt
	r.pinBy = pinnedBy
	return r.pinErr
}

func (r *deckLifecycleRepo) GetThreadSummary(_ context.Context, threadID int64) (domain.ThreadSummary, error) {
	return domain.ThreadSummary{ID: threadID}, nil
}

func (r *deckLifecycleRepo) AppendThreadSystemMessage(_ context.Context, _ domain.ThreadSummary, _ *int64, _ *int64, _ string, _ string, _ json.RawMessage, _ time.Time) (int64, error) {
	r.messageCalls++
	return r.nextMsgID, r.messageErr
}

func (r *deckLifecycleRepo) RecordDeckVisit(_ context.Context, _, _, _ int64, _ time.Time) (bool, error) {
	return r.visitFound, r.visitErr
}

func newDeckLifecycleService(tx ports.TxManager, repo ports.ContentRepository) *ContentService {
	return NewContentService(tx, repo, nil, nil, domain.SecretKeyRing{})
}

// Archiving a deck writes the markers and the system message in one transaction,
// and returns the message id the caller publishes.
func TestArchiveDeckWritesMarkersAndMessageTogether(t *testing.T) {
	repo := &deckLifecycleRepo{nextMsgID: 42}
	tx := &deckLifecycleTx{}
	svc := newDeckLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	who := "operator"

	msgID, err := svc.ArchiveDeck(context.Background(), 3, 9, &now, &who, DeckSystemEvent{
		CausedByAgent: 5,
		Content:       `operator archived "Deck"`,
		EventData:     json.RawMessage(`{"archive_doc":"archiver"}`),
		Now:           now,
	})

	if err != nil {
		t.Fatalf("ArchiveDeck = %v, want nil", err)
	}
	if msgID != 42 {
		t.Fatalf("ArchiveDeck message id = %d, want 42", msgID)
	}
	if tx.calls != 1 {
		t.Fatalf("ArchiveDeck opened %d transactions, want 1", tx.calls)
	}
	if repo.archiveCalls != 1 || repo.archiveAt == nil || !repo.archiveAt.Equal(now) || repo.archiveBy == nil || *repo.archiveBy != who {
		t.Fatalf("archive writes = %d (at %v by %v), want 1 at %v by %q", repo.archiveCalls, repo.archiveAt, repo.archiveBy, now, who)
	}
	if repo.messageCalls != 1 {
		t.Fatalf("system message writes = %d, want 1", repo.messageCalls)
	}
}

// Restoring is the same gesture with no marker: both stay nil and the message is
// still written in the same transaction.
func TestArchiveDeckRestoresWhenMarkersAreNil(t *testing.T) {
	repo := &deckLifecycleRepo{nextMsgID: 7}
	tx := &deckLifecycleTx{}
	svc := newDeckLifecycleService(tx, repo)

	if _, err := svc.ArchiveDeck(context.Background(), 3, 9, nil, nil, DeckSystemEvent{Now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("ArchiveDeck(restore) = %v, want nil", err)
	}
	if repo.archiveAt != nil || repo.archiveBy != nil {
		t.Fatalf("restore markers = (%v, %v), want both nil", repo.archiveAt, repo.archiveBy)
	}
	if tx.calls != 1 || repo.messageCalls != 1 {
		t.Fatalf("restore opened %d transactions and %d messages, want 1 and 1", tx.calls, repo.messageCalls)
	}
}

// A repository failure fails the whole gesture: no message id is returned, so the
// caller never publishes a line that was not written.
func TestArchiveDeckStopsWhenTheMarkerWriteFails(t *testing.T) {
	repoErr := errors.New("decks write failed")
	repo := &deckLifecycleRepo{archiveErr: repoErr}
	tx := &deckLifecycleTx{}
	svc := newDeckLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	msgID, err := svc.ArchiveDeck(context.Background(), 3, 9, &now, nil, DeckSystemEvent{Now: now})

	if !errors.Is(err, repoErr) {
		t.Fatalf("ArchiveDeck error = %v, want the repository failure %v", err, repoErr)
	}
	if msgID != 0 {
		t.Fatalf("ArchiveDeck message id = %d, want 0 on failure", msgID)
	}
	if repo.messageCalls != 0 {
		t.Fatalf("system message writes = %d, want 0", repo.messageCalls)
	}
}

// Pinning moves the link and the deck in one transaction with its message, and the
// markers reach the repository unchanged.
func TestPinDeckWritesLinkAndMessageTogether(t *testing.T) {
	repo := &deckLifecycleRepo{nextMsgID: 11}
	tx := &deckLifecycleTx{}
	svc := newDeckLifecycleService(tx, repo)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	who := "operator"

	msgID, err := svc.PinDeck(context.Background(), 9, 3, &now, &who, DeckSystemEvent{
		CausedByAgent: 5,
		Content:       `operator pinned "Deck"`,
		EventData:     json.RawMessage(`{"epingle_doc":"epingler"}`),
		Now:           now,
	})

	if err != nil {
		t.Fatalf("PinDeck = %v, want nil", err)
	}
	if msgID != 11 {
		t.Fatalf("PinDeck message id = %d, want 11", msgID)
	}
	if tx.calls != 1 || repo.pinCalls != 1 || repo.messageCalls != 1 {
		t.Fatalf("PinDeck used %d transactions, %d link writes, %d messages, want 1 of each", tx.calls, repo.pinCalls, repo.messageCalls)
	}
	if repo.pinAt == nil || !repo.pinAt.Equal(now) || repo.pinBy == nil || *repo.pinBy != who {
		t.Fatalf("PinDeck markers = (%v, %v), want (%v, %q)", repo.pinAt, repo.pinBy, now, who)
	}

	if _, err := svc.PinDeck(context.Background(), 9, 3, nil, nil, DeckSystemEvent{Now: now}); err != nil {
		t.Fatalf("PinDeck(unpin) = %v, want nil", err)
	}
	if repo.pinAt != nil || repo.pinBy != nil {
		t.Fatalf("unpin markers = (%v, %v), want both nil", repo.pinAt, repo.pinBy)
	}
}

// A visit on a deck that does not belong to the thread answers the 404 the handler
// used to build itself, and a failing write is reported rather than swallowed.
func TestRecordDeckVisitAnswersNotFoundOutsideTheThread(t *testing.T) {
	svc := newDeckLifecycleService(&deckLifecycleTx{}, &deckLifecycleRepo{visitFound: false})
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	err := svc.RecordDeckVisit(context.Background(), 4, 9, 3, now)
	if err == nil {
		t.Fatal("RecordDeckVisit on a deck outside the thread = nil, want a not found error")
	}
	var refusal *domain.Refusal
	if !errors.As(err, &refusal) || !errors.Is(refusal.Kind, domain.ErrNotFound) {
		t.Fatalf("RecordDeckVisit error = %v, want a not found refusal", err)
	}

	repoErr := errors.New("deck_reads write failed")
	svc = newDeckLifecycleService(&deckLifecycleTx{}, &deckLifecycleRepo{visitFound: true, visitErr: repoErr})
	if err := svc.RecordDeckVisit(context.Background(), 4, 9, 3, now); !errors.Is(err, repoErr) {
		t.Fatalf("RecordDeckVisit error = %v, want the repository failure %v", err, repoErr)
	}
}
