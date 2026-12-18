package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type stubUIQuestionsRepo struct {
	ports.UIRepository
	question        ports.UIQuestionActionRow
	questionErr     error
	recipientID     int64
	recipientHandle string
	recipientErr    error
	answerMsgID     int64
	answerResolved  bool
	answerErr       error
	gotAnswerParams ports.AnswerUIQuestionTxParams
	closeMsgID      int64
	closeResolved   bool
	closeErr        error
	gotCloseParams  ports.CloseUIQuestionTxParams
	target          ports.UIAnnouncementActionTarget
	targetErr       error
	isMember        bool
	isMemberErr     error
	takeID          int64
	alreadyTaken    bool
	takeErr         error
	released        bool
	releaseErr      error
}

func (s *stubUIQuestionsRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return s.question, s.questionErr
}
func (s *stubUIQuestionsRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return s.recipientID, s.recipientHandle, s.recipientErr
}
func (s *stubUIQuestionsRepo) AnswerUIQuestionTx(_ context.Context, p ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	s.gotAnswerParams = p
	return s.answerMsgID, s.answerResolved, s.answerErr
}
func (s *stubUIQuestionsRepo) CloseUIQuestionTx(_ context.Context, p ports.CloseUIQuestionTxParams) (int64, bool, error) {
	s.gotCloseParams = p
	return s.closeMsgID, s.closeResolved, s.closeErr
}
func (s *stubUIQuestionsRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return s.target, s.targetErr
}
func (s *stubUIQuestionsRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return s.isMember, s.isMemberErr
}
func (s *stubUIQuestionsRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return s.takeID, s.alreadyTaken, s.takeErr
}
func (s *stubUIQuestionsRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return s.released, s.releaseErr
}

func assertUIQuestionErrCode(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error (status=%d code=%s), got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T: %v", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("got status=%d code=%s, want status=%d code=%s (msg=%s)", ref.HTTPStatus(), ref.Code, wantStatus, wantCode, ref.Why)
	}
}

func TestAnswerUIQuestionValidationAndErrors(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	actor := domain.Actor{UserID: 7}
	resolvedAt := now.Add(-time.Minute)

	cases := []struct {
		name       string
		repo       *stubUIQuestionsRepo
		in         AnswerUIQuestionInput
		wantStatus int
		wantCode   apiv3.RefusalCode
	}{
		{"invalid request id", &stubUIQuestionsRepo{}, AnswerUIQuestionInput{RequestID: 0, AnswerText: "ok"}, 422, apiv3.CodeInvalidField},
		{"empty body and options", &stubUIQuestionsRepo{}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "   "}, 422, apiv3.CodeInvalidField},
		{"not found", &stubUIQuestionsRepo{questionErr: domain.ErrNotFound}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 404, apiv3.CodeNotFound},
		{"non request", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "message"}}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 422, apiv3.CodeInvalidField},
		{"already answered", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", AnsweredAt: &resolvedAt}}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 409, apiv3.CodeAlreadyResolved},
		{"archived thread", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "archived"}}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 409, apiv3.CodeThreadArchived},
		{"closed thread", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "closed"}}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 409, apiv3.CodeThreadClosed},
		{"not recipient", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "open"}, recipientErr: domain.ErrNotFound}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 403, apiv3.RefusalCode("not_recipient")},
		{"option out of range", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "open", RawOptions: []byte(`["A"]`)}, recipientID: 5, recipientHandle: "op@agora"}, AnswerUIQuestionInput{RequestID: 10, Options: []int{2}}, 422, apiv3.CodeInvalidField},
		{"concurrent tx resolved", &stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "open"}, recipientID: 5, recipientHandle: "op@agora", answerResolved: true}, AnswerUIQuestionInput{RequestID: 10, AnswerText: "yes"}, 409, apiv3.CodeAlreadyResolved},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewUIService(tc.repo, ports.NewFakeClock(now), "test")
			_, err := svc.AnswerUIQuestion(context.Background(), actor, tc.in)
			assertUIQuestionErrCode(t, err, tc.wantStatus, tc.wantCode)
		})
	}
}

func TestAnswerUIQuestionHappyPath(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	repo := &stubUIQuestionsRepo{
		question: ports.UIQuestionActionRow{
			ThreadID:    101,
			ThreadState: "open",
			Kind:        "request",
			RawOptions:  []byte(`["Approve","Reject"]`),
		},
		recipientID:     42,
		recipientHandle: "operator@agora",
		answerMsgID:     900,
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	res, err := svc.AnswerUIQuestion(context.Background(), domain.Actor{UserID: 7}, AnswerUIQuestionInput{
		RequestID:  201,
		Options:    []int{0},
		AnswerText: "  looks good  ",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ReplyMessageID != 900 || res.Content != "Approve — looks good" || res.AuthorHandle != "operator@agora" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if string(repo.gotAnswerParams.OptionsJSON) != "[0]" || *repo.gotAnswerParams.AnswerText != "looks good" {
		t.Fatalf("unexpected tx params: %+v", repo.gotAnswerParams)
	}
}

func TestCloseUIQuestion(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	actor := domain.Actor{UserID: 7}

	t.Run("non-request maps to 404", func(t *testing.T) {
		svc := NewUIService(&stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "message"}}, ports.NewFakeClock(now), "test")
		_, err := svc.CloseUIQuestion(context.Background(), actor, 201, "")
		assertUIQuestionErrCode(t, err, 404, apiv3.CodeNotFound)
	})

	t.Run("closed thread returns 409", func(t *testing.T) {
		svc := NewUIService(&stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "closed"}}, ports.NewFakeClock(now), "test")
		_, err := svc.CloseUIQuestion(context.Background(), actor, 201, "")
		assertUIQuestionErrCode(t, err, 409, apiv3.CodeThreadClosed)
	})

	t.Run("not recipient returns 403", func(t *testing.T) {
		svc := NewUIService(&stubUIQuestionsRepo{question: ports.UIQuestionActionRow{Kind: "request", ThreadState: "open"}, recipientErr: domain.ErrNotFound}, ports.NewFakeClock(now), "test")
		_, err := svc.CloseUIQuestion(context.Background(), actor, 201, "")
		assertUIQuestionErrCode(t, err, 403, apiv3.RefusalCode("not_recipient"))
	})

	t.Run("default reason and truncation", func(t *testing.T) {
		repo := &stubUIQuestionsRepo{
			question:        ports.UIQuestionActionRow{ThreadID: 101, ThreadState: "open", Kind: "request"},
			recipientID:     42,
			recipientHandle: "operator@agora",
			closeMsgID:      901,
		}
		svc := NewUIService(repo, ports.NewFakeClock(now), "test")
		res, err := svc.CloseUIQuestion(context.Background(), actor, 201, "   ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Reason != "Closed by human" || res.SystemMessageID != 901 {
			t.Fatalf("unexpected result: %+v", res)
		}

		longComment := strings.Repeat("a", 250)
		res, err = svc.CloseUIQuestion(context.Background(), actor, 201, longComment)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Reason) != 200 {
			t.Fatalf("reason len = %d, want 200", len(res.Reason))
		}
	})
}

func TestActOnUIAnnouncement(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	actor := domain.Actor{UserID: 7}

	t.Run("invalid action", func(t *testing.T) {
		svc := NewUIService(&stubUIQuestionsRepo{}, ports.NewFakeClock(now), "test")
		_, err := svc.ActOnUIAnnouncement(context.Background(), actor, 201, 42, "poke")
		assertUIQuestionErrCode(t, err, 422, apiv3.CodeInvalidField)
	})

	t.Run("not found", func(t *testing.T) {
		svc := NewUIService(&stubUIQuestionsRepo{targetErr: domain.ErrNotFound}, ports.NewFakeClock(now), "test")
		_, err := svc.ActOnUIAnnouncement(context.Background(), actor, 201, 42, "take")
		assertUIQuestionErrCode(t, err, 404, apiv3.CodeNotFound)
	})

	t.Run("non-member forbidden", func(t *testing.T) {
		svc := NewUIService(&stubUIQuestionsRepo{target: ports.UIAnnouncementActionTarget{TeamID: 9, ThreadID: 101}, isMember: false}, ports.NewFakeClock(now), "test")
		_, err := svc.ActOnUIAnnouncement(context.Background(), actor, 201, 42, "take")
		assertUIQuestionErrCode(t, err, 403, apiv3.CodeTeamAccess)
	})

	t.Run("platform admin bypass and take conflict", func(t *testing.T) {
		repo := &stubUIQuestionsRepo{target: ports.UIAnnouncementActionTarget{TeamID: 9, ThreadID: 101}, alreadyTaken: true}
		svc := NewUIService(repo, ports.NewFakeClock(now), "test")
		_, err := svc.ActOnUIAnnouncement(context.Background(), domain.Actor{UserID: 7, PlatformAdmin: true}, 201, 42, "take")
		assertUIQuestionErrCode(t, err, 409, apiv3.CodeAlreadyTaken)
	})

	t.Run("take and release success and nothing to release", func(t *testing.T) {
		repo := &stubUIQuestionsRepo{target: ports.UIAnnouncementActionTarget{TeamID: 9, ThreadID: 101}, isMember: true, takeID: 55, released: true}
		svc := NewUIService(repo, ports.NewFakeClock(now), "test")
		res, err := svc.ActOnUIAnnouncement(context.Background(), actor, 201, 42, "TAKE")
		if err != nil || !res.Taken || res.TakeID != 55 {
			t.Fatalf("unexpected take result: %+v, err=%v", res, err)
		}
		res, err = svc.ActOnUIAnnouncement(context.Background(), actor, 201, 42, "release")
		if err != nil || res.Taken {
			t.Fatalf("unexpected release result: %+v, err=%v", res, err)
		}
		repo.released = false
		_, err = svc.ActOnUIAnnouncement(context.Background(), actor, 201, 42, "release")
		assertUIQuestionErrCode(t, err, 404, apiv3.CodeNotFound)
	})
}

func (s *stubUIQuestionsRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}
