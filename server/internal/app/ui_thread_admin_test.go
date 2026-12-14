package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type stubUIThreadAdminRepo struct {
	ports.UIRepository
	thread          ports.UIAdminThreadMeta
	threadErr       error
	teamOperable    bool
	teamOperableErr error
	pendingRows     []ports.UIThreadPendingRecipientRow
	pendingErr      error
	closeSysMsgID   int64
	closeLostState  string
	closeNotFound   bool
	closeErr        error
	gotCloseParams  ports.CloseUIThreadTxParams
	reopenSysMsgID  int64
	reopenLostState string
	reopenNotFound  bool
	reopenErr       error
	gotReopenParams ports.ReopenUIThreadTxParams
	renameSysMsgID  int64
	renameErr       error
	renameCalled    bool
	gotRenameParams ports.RenameUIThreadParams
}

func (s *stubUIThreadAdminRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return s.thread, s.threadErr
}
func (s *stubUIThreadAdminRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return s.teamOperable, s.teamOperableErr
}
func (s *stubUIThreadAdminRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return s.pendingRows, s.pendingErr
}
func (s *stubUIThreadAdminRepo) CloseUIThreadTx(_ context.Context, p ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	s.gotCloseParams = p
	return s.closeSysMsgID, s.closeLostState, s.closeNotFound, s.closeErr
}
func (s *stubUIThreadAdminRepo) ReopenUIThreadTx(_ context.Context, p ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	s.gotReopenParams = p
	return s.reopenSysMsgID, s.reopenLostState, s.reopenNotFound, s.reopenErr
}
func (s *stubUIThreadAdminRepo) RenameUIThread(_ context.Context, p ports.RenameUIThreadParams) (int64, error) {
	s.renameCalled = true
	s.gotRenameParams = p
	return s.renameSysMsgID, s.renameErr
}

func assertUIThreadAdminRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error (status=%d code=%s), got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T: %v", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("got status=%d code=%s, want status=%d code=%s (why=%s)", ref.HTTPStatus(), ref.Code, wantStatus, wantCode, ref.Why)
	}
}

func newUIThreadAdminTestService(repo ports.UIRepository, now time.Time) *UIService {
	return NewUIService(repo, ports.NewFakeClock(now), "test")
}

func TestUIThreadAdminOperability(t *testing.T) {
	now := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)
	ownerID := int64(10)
	teamID := int64(20)
	actor := domain.Actor{UserID: 99, UserLogin: "operator"}

	t.Run("not found", func(t *testing.T) {
		_, err := newUIThreadAdminTestService(&stubUIThreadAdminRepo{threadErr: domain.ErrNotFound}, now).AdminReopenThread(context.Background(), actor, 501, "")
		assertUIThreadAdminRefusal(t, err, 404, apiv3.CodeNotFound)
	})
	t.Run("personal non-owner forbidden", func(t *testing.T) {
		repo := &stubUIThreadAdminRepo{thread: ports.UIAdminThreadMeta{ID: 501, Scope: "personal", OwnerUserID: &ownerID, State: "closed"}}
		_, err := newUIThreadAdminTestService(repo, now).AdminReopenThread(context.Background(), actor, 501, "")
		assertUIThreadAdminRefusal(t, err, 403, apiv3.CodeThreadNotOperable)
	})
	t.Run("team non-member forbidden", func(t *testing.T) {
		repo := &stubUIThreadAdminRepo{thread: ports.UIAdminThreadMeta{ID: 501, Scope: "team", TeamID: &teamID, State: "closed"}}
		_, err := newUIThreadAdminTestService(repo, now).AdminReopenThread(context.Background(), actor, 501, "")
		assertUIThreadAdminRefusal(t, err, 403, apiv3.CodeThreadNotOperable)
	})
	t.Run("platform admin bypasses operability", func(t *testing.T) {
		repo := &stubUIThreadAdminRepo{
			thread:         ports.UIAdminThreadMeta{ID: 501, Subject: "Sub", Scope: "personal", OwnerUserID: &ownerID, State: "closed"},
			reopenSysMsgID: 77,
		}
		res, err := newUIThreadAdminTestService(repo, now).AdminReopenThread(context.Background(), domain.Actor{UserID: 99, PlatformAdmin: true}, 501, "")
		if err != nil || res.SystemMessageID != 77 {
			t.Fatalf("got res=%+v err=%v, want sysMsgID=77", res, err)
		}
	})
}

func TestAdminCloseThread(t *testing.T) {
	now := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)
	ownerID := int64(10)
	actor := domain.Actor{UserID: ownerID, UserLogin: "owner"}

	t.Run("non-open returns 409", func(t *testing.T) {
		repo := &stubUIThreadAdminRepo{thread: ports.UIAdminThreadMeta{ID: 502, Scope: "personal", OwnerUserID: &ownerID, State: "closed"}}
		_, err := newUIThreadAdminTestService(repo, now).AdminCloseThread(context.Background(), actor, 502, "", false, nil)
		assertUIThreadAdminRefusal(t, err, 409, apiv3.CodeThreadClosed)
	})

	t.Run("pending requests guardrail skips human agent resolution", func(t *testing.T) {
		repo := &stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 502, Scope: "personal", OwnerUserID: &ownerID, State: "open"},
			pendingRows: []ports.UIThreadPendingRecipientRow{
				{RequestID: 100, Handle: "codex@box", SessionCode: "abc"},
				{RequestID: 100, Handle: "user@agora"},
			},
		}
		resolverCalled := false
		res, err := newUIThreadAdminTestService(repo, now).AdminCloseThread(context.Background(), actor, 502, "", false, func(context.Context) (int64, error) {
			resolverCalled = true
			return 42, nil
		})
		if err != nil || resolverCalled {
			t.Fatalf("err=%v resolverCalled=%v, want nil/false", err, resolverCalled)
		}
		if len(res.Pending) != 1 || len(res.Pending[0].Recipients) != 2 || res.Pending[0].Recipients[0] != "codex@box#abc" || res.Pending[0].Recipients[1] != "user@agora" {
			t.Fatalf("unexpected pending requests: %+v", res.Pending)
		}
	})

	t.Run("confirm=true closes and truncates decision to 500 runes", func(t *testing.T) {
		repo := &stubUIThreadAdminRepo{
			thread:        ports.UIAdminThreadMeta{ID: 502, Subject: "Topic", Scope: "personal", OwnerUserID: &ownerID, State: "open"},
			closeSysMsgID: 88,
		}
		res, err := newUIThreadAdminTestService(repo, now).AdminCloseThread(context.Background(), actor, 502, strings.Repeat("é", 550), true, func(context.Context) (int64, error) {
			return 42, nil
		})
		if err != nil || res.SystemMessageID != 88 || res.ClosedAt != now {
			t.Fatalf("unexpected close result res=%+v err=%v", res, err)
		}
		if got := utf8.RuneCountInString(repo.gotCloseParams.DecisionText); got != 500 {
			t.Fatalf("expected decision text truncated to 500 runes, got %d", got)
		}
	})

	t.Run("lost transition maps not found and conflict", func(t *testing.T) {
		resolve42 := func(context.Context) (int64, error) { return 42, nil }
		_, err := newUIThreadAdminTestService(&stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 502, Scope: "personal", OwnerUserID: &ownerID, State: "open"}, closeNotFound: true,
		}, now).AdminCloseThread(context.Background(), actor, 502, "", true, resolve42)
		assertUIThreadAdminRefusal(t, err, 404, apiv3.CodeNotFound)

		_, err = newUIThreadAdminTestService(&stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 502, Scope: "personal", OwnerUserID: &ownerID, State: "open"}, closeLostState: "closed",
		}, now).AdminCloseThread(context.Background(), actor, 502, "", true, resolve42)
		assertUIThreadAdminRefusal(t, err, 409, apiv3.CodeAlreadyClosed)
	})
}

func TestAdminReopenAndRenameThread(t *testing.T) {
	now := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)
	ownerID := int64(10)
	actor := domain.Actor{UserID: ownerID, UserLogin: "owner"}

	t.Run("reopen already open or archived", func(t *testing.T) {
		svc := newUIThreadAdminTestService(&stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 503, Scope: "personal", OwnerUserID: &ownerID, State: "open"},
		}, now)
		_, err := svc.AdminReopenThread(context.Background(), actor, 503, "")
		assertUIThreadAdminRefusal(t, err, 409, apiv3.CodeAlreadyOpen)

		svc = newUIThreadAdminTestService(&stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 503, Scope: "personal", OwnerUserID: &ownerID, State: "archived"},
		}, now)
		_, err = svc.AdminReopenThread(context.Background(), actor, 503, "")
		assertUIThreadAdminRefusal(t, err, 409, apiv3.CodeThreadArchived)
	})

	t.Run("reopen lost transition", func(t *testing.T) {
		svc := newUIThreadAdminTestService(&stubUIThreadAdminRepo{
			thread:          ports.UIAdminThreadMeta{ID: 503, Scope: "personal", OwnerUserID: &ownerID, State: "closed"},
			reopenLostState: "open",
		}, now)
		_, err := svc.AdminReopenThread(context.Background(), actor, 503, "resume")
		assertUIThreadAdminRefusal(t, err, 409, apiv3.CodeAlreadyOpen)
	})

	t.Run("rename validation and lifecycle", func(t *testing.T) {
		svc := newUIThreadAdminTestService(&stubUIThreadAdminRepo{}, now)
		_, err := svc.AdminRenameThread(context.Background(), actor, 504, "ab")
		assertUIThreadAdminRefusal(t, err, 422, apiv3.CodeInvalidField)
		_, err = svc.AdminRenameThread(context.Background(), actor, 504, "line1\nline2")
		assertUIThreadAdminRefusal(t, err, 422, apiv3.CodeInvalidField)

		svc = newUIThreadAdminTestService(&stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 504, Subject: "Old", Scope: "personal", OwnerUserID: &ownerID, State: "archived"},
		}, now)
		_, err = svc.AdminRenameThread(context.Background(), actor, 504, "New Subject")
		assertUIThreadAdminRefusal(t, err, 409, apiv3.CodeThreadArchived)

		noopRepo := &stubUIThreadAdminRepo{
			thread: ports.UIAdminThreadMeta{ID: 504, Subject: "Same Subject", Scope: "personal", OwnerUserID: &ownerID, State: "open"},
		}
		res, err := newUIThreadAdminTestService(noopRepo, now).AdminRenameThread(context.Background(), actor, 504, "  Same Subject  ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Renamed || noopRepo.renameCalled {
			t.Fatalf("expected no-op rename, got %+v (called=%v)", res, noopRepo.renameCalled)
		}

		happyRepo := &stubUIThreadAdminRepo{
			thread:         ports.UIAdminThreadMeta{ID: 504, Subject: "Old Subject", Scope: "personal", OwnerUserID: &ownerID, State: "open"},
			renameSysMsgID: 91,
		}
		res, err = newUIThreadAdminTestService(happyRepo, now).AdminRenameThread(context.Background(), actor, 504, "New Subject")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.Renamed || res.SystemMessageID != 91 || happyRepo.gotRenameParams.NewSubject != "New Subject" {
			t.Fatalf("unexpected rename result: %+v", res)
		}
	})
}
