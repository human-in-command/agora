package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type stubUIEraseRepo struct {
	ports.UIRepository
	participantFound bool
	agentID          int64
	signer           string

	docFound bool
	docTitle string
	notices  []ports.ErasedAttachedNotice
	docCall  ports.EraseDocumentParams

	attFound bool
	attRow   ports.EraseAttachmentRow
	markCall ports.MarkAttachmentErasedParams

	msgFound  bool
	msgSystem bool
	msgResult ports.EraseMessageResult
	msgCall   ports.EraseMessageParams
}

var _ ports.UIEraseRepository = (*stubUIEraseRepo)(nil)

func (s *stubUIEraseRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	if !s.participantFound {
		return 0, "", domain.ErrNotFound
	}
	return s.agentID, s.signer, nil
}

func (s *stubUIEraseRepo) EraseDocumentTx(_ context.Context, p ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	s.docCall = p
	if !s.docFound {
		return ports.EraseDocumentResult{}, domain.ErrNotFound
	}
	return ports.EraseDocumentResult{Title: s.docTitle, AttachedNotices: s.notices}, nil
}

func (s *stubUIEraseRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	if !s.attFound {
		return ports.EraseAttachmentRow{}, domain.ErrNotFound
	}
	return s.attRow, nil
}

func (s *stubUIEraseRepo) MarkAttachmentErasedTx(_ context.Context, p ports.MarkAttachmentErasedParams) error {
	s.markCall = p
	return nil
}

func (s *stubUIEraseRepo) EraseMessageTx(_ context.Context, p ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	s.msgCall = p
	if !s.msgFound {
		return ports.EraseMessageResult{}, domain.ErrNotFound
	}
	if s.msgSystem {
		return ports.EraseMessageResult{}, domain.ErrConflict
	}
	return s.msgResult, nil
}

func TestUIEraseGuardrails(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}
	openThread := domain.ThreadSummary{ID: 10, Subject: "Test", State: domain.ThreadStateOpen}
	archivedThread := domain.ThreadSummary{ID: 10, Subject: "Test", State: domain.ThreadStateArchived}

	svc := NewUIService(&stubUIEraseRepo{participantFound: false}, ports.NewFakeClock(now), "test")

	if _, err := svc.ValidateEraseReason("   "); err == nil {
		t.Fatal("expected empty reason error")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}

	tooLong := strings.Repeat("a", maxEraseReasonRunes+1)
	if _, err := svc.ValidateEraseReason(tooLong); err == nil {
		t.Fatal("expected too-long reason error")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}

	if _, _, err := svc.VerifyParticipatingHumanForErase(context.Background(), alice, archivedThread); err == nil {
		t.Fatal("expected archived thread error")
	} else {
		assertRefusalStatus(t, err, http.StatusConflict)
	}

	if _, _, err := svc.VerifyParticipatingHumanForErase(context.Background(), alice, openThread); err == nil {
		t.Fatal("expected non-participant error")
	} else {
		assertRefusalStatus(t, err, http.StatusForbidden)
	}
}

func TestUIEraseNotFoundAndSystemLine(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}
	openThread := domain.ThreadSummary{ID: 10, Subject: "Test", State: domain.ThreadStateOpen}

	repo := &stubUIEraseRepo{participantFound: true, agentID: 2, signer: "alice@host", msgFound: true, msgSystem: true}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	_, err := svc.EraseDocument(context.Background(), alice, openThread, 42, "cleanup")
	assertRefusalStatus(t, err, http.StatusNotFound)

	_, err = svc.PrepareAttachmentErase(context.Background(), alice, openThread, 42, "cleanup")
	assertRefusalStatus(t, err, http.StatusNotFound)

	_, err = svc.EraseMessage(context.Background(), alice, openThread, 42, "cleanup")
	assertRefusalStatus(t, err, http.StatusConflict)

	repo.msgFound = false
	_, err = svc.EraseMessage(context.Background(), alice, openThread, 42, "cleanup")
	assertRefusalStatus(t, err, http.StatusNotFound)
}

func TestUIEraseHappyPaths(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}
	openThread := domain.ThreadSummary{ID: 10, Subject: "Test", State: domain.ThreadStateOpen}
	msgID := int64(50)

	repo := &stubUIEraseRepo{
		participantFound: true,
		agentID:          2,
		signer:           "alice@host",
		docFound:         true,
		docTitle:         "Spec",
		notices:          []ports.ErasedAttachedNotice{{ThreadID: 20, MessageID: 55}},
		attFound:         true,
		attRow:           ports.EraseAttachmentRow{Name: "notes.txt", ObjectKey: "obj/1", MessageID: &msgID, SHA256Hex: "abcd"},
		msgFound:         true,
		msgResult:        ports.EraseMessageResult{ID: 50, ThreadID: 10, Kind: "message", CreatedAt: now},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	docOut, err := svc.EraseDocument(context.Background(), alice, openThread, 42, "  obsolete  ")
	if err != nil {
		t.Fatalf("EraseDocument: %v", err)
	}
	if docOut.Title != "Spec" || len(docOut.AttachedNotices) != 1 || repo.docCall.Reason != "obsolete" {
		t.Fatalf("unexpected doc erase result: %+v (call=%+v)", docOut, repo.docCall)
	}

	prep, err := svc.PrepareAttachmentErase(context.Background(), alice, openThread, 7, "remove")
	if err != nil {
		t.Fatalf("PrepareAttachmentErase: %v", err)
	}
	if err := svc.CompleteAttachmentErase(context.Background(), prep); err != nil {
		t.Fatalf("CompleteAttachmentErase: %v", err)
	}
	if repo.markCall.AttachmentID != 7 || repo.markCall.Signer != "alice@host" || !repo.markCall.Now.Equal(now) {
		t.Fatalf("unexpected mark attachment call: %+v", repo.markCall)
	}

	msgRes, err := svc.EraseMessage(context.Background(), alice, openThread, 50, "typo")
	if err != nil {
		t.Fatalf("EraseMessage: %v", err)
	}
	if msgRes.ID != 50 || repo.msgCall.Reason != "typo" {
		t.Fatalf("unexpected message erase result: %+v (call=%+v)", msgRes, repo.msgCall)
	}
}
