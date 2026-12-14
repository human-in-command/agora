package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type entryMandateClock struct{ now time.Time }

func (c entryMandateClock) Now() time.Time { return c.now }

type entryMandateStubRepo struct {
	ports.MessagingRepository
	meta          ports.ThreadEntryMeta
	metaErr       error
	teamMember    bool
	participant   bool
	recentCount   int
	createdReqID  int64
	creator       ports.ThreadCreatorInfo
	sessionOpen   bool
	pending       []ports.PendingEntryRequestRow
	deletedReqID  int64
	breadcrumbTo  int64
	breadcrumbMsg string
	mandateRow    ports.ThreadMandateLockRow
	mandateErr    error
	mandateMsgID  int64
	thread        domain.Thread
}

func (r *entryMandateStubRepo) GetThreadEntryMeta(context.Context, int64) (ports.ThreadEntryMeta, error) {
	return r.meta, r.metaErr
}
func (r *entryMandateStubRepo) IsNonGuestTeamMember(context.Context, int64, int64) (bool, error) {
	return r.teamMember, nil
}
func (r *entryMandateStubRepo) IsSessionThreadParticipant(context.Context, int64, int64, int64) (bool, error) {
	return r.participant, nil
}
func (r *entryMandateStubRepo) CountRecentEntryRequests(context.Context, int64, int64, time.Time) (int, error) {
	return r.recentCount, nil
}
func (r *entryMandateStubRepo) CreateEntryRequest(context.Context, int64, int64, int64, string, time.Time) (int64, error) {
	return r.createdReqID, nil
}
func (r *entryMandateStubRepo) GetAgentIdentityByID(context.Context, int64) (ports.ThreadCreatorInfo, error) {
	return r.creator, nil
}
func (r *entryMandateStubRepo) IsSessionOpen(context.Context, int64) (bool, error) {
	return r.sessionOpen, nil
}
func (r *entryMandateStubRepo) InsertSignalBreadcrumb(_ context.Context, toAgent, _ int64, line string, _ *int64, _ time.Time, _ *int64) error {
	r.breadcrumbTo = toAgent
	r.breadcrumbMsg = line
	return nil
}
func (r *entryMandateStubRepo) ListPendingEntryRequests(context.Context, int64) ([]ports.PendingEntryRequestRow, error) {
	return r.pending, nil
}
func (r *entryMandateStubRepo) DeleteEntryRequest(_ context.Context, reqID int64) error {
	r.deletedReqID = reqID
	return nil
}
func (r *entryMandateStubRepo) TakeThreadMandateTx(_ context.Context, _ ports.TakeThreadMandateTxParams, checkAllowed func(ports.ThreadMandateLockRow) error) (int64, error) {
	if r.mandateErr != nil {
		return 0, r.mandateErr
	}
	if err := checkAllowed(r.mandateRow); err != nil {
		return 0, err
	}
	return r.mandateMsgID, nil
}
func (r *entryMandateStubRepo) GetThread(context.Context, int64) (domain.Thread, error) {
	return r.thread, nil
}
func (r *entryMandateStubRepo) ListParticipants(context.Context, int64) ([]domain.ThreadParticipant, error) {
	return nil, nil
}
func (r *entryMandateStubRepo) GetAgentHandle(context.Context, int64) (string, error) {
	return "dev@host-a", nil
}
func (r *entryMandateStubRepo) FindParticipant(_ context.Context, threadID, agentID int64, sessionID *int64) (domain.ThreadParticipant, bool, error) {
	return domain.ThreadParticipant{ThreadID: threadID, AgentID: agentID, SessionID: sessionID}, true, nil
}

func assertRefusalStatusCode(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("got status=%d code=%q, want status=%d code=%q", ref.HTTPStatus(), ref.Code, wantStatus, wantCode)
	}
}

func TestCreateJoinRequestValidationAndFlow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	sessActor := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 2, SessionID: 3, AgentName: "dev", MachineName: "host-a", SessionCode: "abcde"}

	svc := NewMessagingService(nil, &entryMandateStubRepo{}, nil, nil, entryMandateClock{now: now})
	_, err := svc.CreateJoinRequest(ctx, domain.Actor{Kind: domain.ActorOperator, UserID: 1}, 10, "need access")
	assertRefusalStatusCode(t, err, 403, apiv3.CodeAccessDenied)

	_, err = svc.CreateJoinRequest(ctx, sessActor, 10, "   ")
	assertRefusalStatusCode(t, err, 422, apiv3.CodeInvalidField)

	freeRepo := &entryMandateStubRepo{meta: ports.ThreadEntryMeta{State: domain.ThreadStateOpen, Access: "libre", Scope: "personal"}}
	res, err := NewMessagingService(nil, freeRepo, nil, nil, entryMandateClock{now: now}).CreateJoinRequest(ctx, sessActor, 10, "need access")
	if err != nil || !res.Free || res.ThreadID != 10 {
		t.Fatalf("expected free join result, got res=%+v err=%v", res, err)
	}

	rateRepo := &entryMandateStubRepo{meta: ports.ThreadEntryMeta{State: domain.ThreadStateOpen, Access: "invitation", Scope: "personal"}, recentCount: 1}
	_, err = NewMessagingService(nil, rateRepo, nil, nil, entryMandateClock{now: now}).CreateJoinRequest(ctx, sessActor, 10, "need access")
	assertRefusalStatusCode(t, err, 429, "recent_request")

	okRepo := &entryMandateStubRepo{
		meta:         ports.ThreadEntryMeta{State: domain.ThreadStateOpen, Access: "invitation", Scope: "personal", CreatedBy: 77},
		createdReqID: 501,
		creator:      ports.ThreadCreatorInfo{AgentName: "coord", MachineName: "host-b", AgentType: "agent"},
	}
	res, err = NewMessagingService(nil, okRepo, nil, nil, entryMandateClock{now: now}).CreateJoinRequest(ctx, sessActor, 10, "reviewing")
	if err != nil || res.ID != 501 || res.Channel != "breadcrumb" || okRepo.breadcrumbTo != 77 {
		t.Fatalf("unexpected create join result: res=%+v breadcrumbTo=%d err=%v", res, okRepo.breadcrumbTo, err)
	}
}

func TestRejectJoinRequestMatching(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	admin := domain.Actor{Kind: domain.ActorOperator, UserID: 1, PlatformAdmin: true, AgentID: 99}

	repo := &entryMandateStubRepo{
		thread: domain.Thread{ID: 10, Scope: "personal", OwnerUserID: &admin.UserID},
		pending: []ports.PendingEntryRequestRow{
			{ID: 101, AgentID: 11, SessionID: 21, AgentName: "worker-a", MachineName: "host-a", SessionCode: "c1111", SessionRole: "reviewer"},
			{ID: 102, AgentID: 12, SessionID: 22, AgentName: "worker-b", MachineName: "host-a", SessionCode: "c2222", SessionRole: "tester"},
		},
	}
	svc := NewMessagingService(nil, repo, nil, nil, entryMandateClock{now: now})

	_, err := svc.RejectJoinRequest(ctx, admin, 10, "", "no")
	assertRefusalStatusCode(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.RejectJoinRequest(ctx, admin, 10, "host-a", "no")
	assertRefusalStatusCode(t, err, 404, apiv3.CodeNotFound)

	res, err := svc.RejectJoinRequest(ctx, admin, 10, "#c2222", "full")
	if err != nil || res.RejectedID != 102 || repo.deletedReqID != 102 || repo.breadcrumbTo != 12 {
		t.Fatalf("unexpected reject result: res=%+v deleted=%d err=%v", res, repo.deletedReqID, err)
	}
}

func TestTakeThreadMandateValidationAndGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	sessActor := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 2, SessionID: 3, AgentName: "dev", MachineName: "host-a"}

	svc := NewMessagingService(nil, &entryMandateStubRepo{
		mandateRow: ports.ThreadMandateLockRow{State: domain.ThreadStateOpen, IsParticipant: true},
	}, nil, nil, entryMandateClock{now: now})

	_, err := svc.TakeThreadMandate(ctx, sessActor, 10, "", "line1\nline2")
	assertRefusalStatusCode(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.TakeThreadMandate(ctx, sessActor, 10, now.Add(5*time.Minute).Format(time.RFC3339), "take over")
	assertRefusalStatusCode(t, err, 422, apiv3.CodeInvalidField)

	fixedSvc := NewMessagingService(nil, &entryMandateStubRepo{
		mandateRow: ports.ThreadMandateLockRow{State: domain.ThreadStateOpen, IsParticipant: true, MandateMode: "fixed"},
	}, nil, nil, entryMandateClock{now: now})
	_, err = fixedSvc.TakeThreadMandate(ctx, sessActor, 10, "", "take over")
	assertRefusalStatusCode(t, err, 409, apiv3.CodeMandateFixed)

	okSvc := NewMessagingService(nil, &entryMandateStubRepo{
		mandateRow:   ports.ThreadMandateLockRow{State: domain.ThreadStateOpen, IsParticipant: true},
		mandateMsgID: 888,
		thread:       domain.Thread{ID: 10, Scope: "personal", OwnerUserID: &sessActor.UserID},
	}, nil, nil, entryMandateClock{now: now})
	res, err := okSvc.TakeThreadMandate(ctx, sessActor, 10, "", "take over")
	if err != nil || res.SystemMessageID != 888 || res.Thread.ID != 10 {
		t.Fatalf("unexpected TakeThreadMandate result: res=%+v err=%v", res, err)
	}
}
