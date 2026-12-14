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

type sessionSupportStubRepo struct {
	ports.SessionRepository
	guestMeta       []ports.GuestMessageMetaRow
	guestMetaErr    error
	outages         []ports.ActiveToolOutageRow
	outagesErr      error
	spawnParams     []ports.SessionLaunchParamsRow
	spawnParamsErr  error
	openSessions    []ports.CandidateOpenSessionRow
	openErr         error
	idleAgents      []ports.CandidateIdleAgentRow
	idleErr         error
	ownerUserID     int64
	ownerErr        error
	servedWelcome   ports.ServedWelcomeRow
	servedErr       error
	userDisplayName string
	userDisplayErr  error

	guestMetaCalled       bool
	outagesCalled         bool
	spawnParamsCalled     bool
	userDisplayNameCalled bool
}

var _ ports.SessionSupportRepository = (*sessionSupportStubRepo)(nil)

func (r *sessionSupportStubRepo) GetSessionOwnerUserID(context.Context, int64) (int64, error) {
	if r.ownerErr != nil {
		return 0, r.ownerErr
	}
	return r.ownerUserID, nil
}

func (r *sessionSupportStubRepo) GetServedWelcome(context.Context, int64) (ports.ServedWelcomeRow, error) {
	if r.servedErr != nil {
		return ports.ServedWelcomeRow{}, r.servedErr
	}
	return r.servedWelcome, nil
}

func (r *sessionSupportStubRepo) GetUserDisplayName(context.Context, int64) (string, error) {
	r.userDisplayNameCalled = true
	if r.userDisplayErr != nil {
		return "", r.userDisplayErr
	}
	return r.userDisplayName, nil
}

func (r *sessionSupportStubRepo) ListGuestMessageMeta(context.Context, []int64) ([]ports.GuestMessageMetaRow, error) {
	r.guestMetaCalled = true
	if r.guestMetaErr != nil {
		return nil, r.guestMetaErr
	}
	return r.guestMeta, nil
}

func (r *sessionSupportStubRepo) ListActiveToolOutages(context.Context, []int64) ([]ports.ActiveToolOutageRow, error) {
	r.outagesCalled = true
	if r.outagesErr != nil {
		return nil, r.outagesErr
	}
	return r.outages, nil
}

func (r *sessionSupportStubRepo) ListSessionSpawnParameters(context.Context, []int64) ([]ports.SessionLaunchParamsRow, error) {
	r.spawnParamsCalled = true
	if r.spawnParamsErr != nil {
		return nil, r.spawnParamsErr
	}
	return r.spawnParams, nil
}

func (r *sessionSupportStubRepo) ListCandidateOpenSessions(context.Context, int64, int64) ([]ports.CandidateOpenSessionRow, error) {
	if r.openErr != nil {
		return nil, r.openErr
	}
	return r.openSessions, nil
}

func (r *sessionSupportStubRepo) ListCandidateIdleAgents(context.Context, int64, int64) ([]ports.CandidateIdleAgentRow, error) {
	if r.idleErr != nil {
		return nil, r.idleErr
	}
	return r.idleAgents, nil
}

func TestSessionSupportEmptyInputsSkipRepo(t *testing.T) {
	t.Parallel()
	repo := &sessionSupportStubRepo{}
	svc := NewSessionService(nil, repo, nil, nil, "test")
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	meta, err := svc.ListGuestMessageMeta(ctx, nil)
	if err != nil || meta != nil || repo.guestMetaCalled {
		t.Fatalf("expected empty guest meta to skip repo, got meta=%v err=%v called=%v", meta, err, repo.guestMetaCalled)
	}

	outages, err := svc.ListActiveToolOutages(ctx, nil, now)
	if err != nil || outages != nil || repo.outagesCalled {
		t.Fatalf("expected empty outages to skip repo, got outages=%v err=%v called=%v", outages, err, repo.outagesCalled)
	}

	levels, err := svc.RequestedSessionLevels(ctx, nil)
	if err != nil || len(levels) != 0 || repo.spawnParamsCalled {
		t.Fatalf("expected empty levels to skip repo, got levels=%v err=%v called=%v", levels, err, repo.spawnParamsCalled)
	}
}

func TestListActiveToolOutagesNormalizationAndFallback(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 15, 0, 0, time.UTC)
	explicitSince := now.Add(-10 * time.Minute)
	updatedAt := now.Add(-5 * time.Minute)
	repo := &sessionSupportStubRepo{
		outages: []ports.ActiveToolOutageRow{
			{MachineID: 10, Tool: "  Claude-Code ", Since: &explicitSince, UpdatedAt: updatedAt, MachineName: "host-a"},
			{MachineID: 20, Tool: "CODEX", Since: nil, UpdatedAt: updatedAt, MachineName: "host-b"},
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	outages, err := svc.ListActiveToolOutages(context.Background(), []int64{10, 20}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(outages) != 2 {
		t.Fatalf("expected 2 outages, got %d", len(outages))
	}
	if outages[0].Tool != "claude-code" || outages[0].Since == nil || !outages[0].Since.Equal(explicitSince) {
		t.Fatalf("unexpected first outage: %+v", outages[0])
	}
	if outages[1].Tool != "codex" || outages[1].Since == nil || !outages[1].Since.Equal(updatedAt) {
		t.Fatalf("expected fallback to updatedAt for second outage, got %+v", outages[1])
	}
	if outages[0].Text == "" || outages[1].Text == "" {
		t.Fatalf("expected formatted outage text, got %+v", outages)
	}
}

func TestRequestedSessionLevelsParsesValidAndIgnoresInvalid(t *testing.T) {
	t.Parallel()
	repo := &sessionSupportStubRepo{
		spawnParams: []ports.SessionLaunchParamsRow{
			{SessionID: 10, Parameters: []byte(`{"level":"expert"}`)},
			{SessionID: 20, Parameters: []byte(`{invalid-json`)},
			{SessionID: 42, Parameters: []byte(`{"other":"value"}`)},
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	levels, err := svc.RequestedSessionLevels(context.Background(), []int64{10, 20, 42})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(levels) != 1 || levels[10] == "" {
		t.Fatalf("expected only session 10 to have a parsed level, got %v", levels)
	}
}

func TestSessionSupportPassThroughAndErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	repo := &sessionSupportStubRepo{
		guestMeta:    []ports.GuestMessageMetaRow{{ID: 10, Kind: "human"}},
		openSessions: []ports.CandidateOpenSessionRow{{ID: 20, Code: "abcde", AgentName: "dev"}},
		idleAgents:   []ports.CandidateIdleAgentRow{{AgentName: "bot", MachineID: 42, LastSeenAt: now}},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	if meta, err := svc.ListGuestMessageMeta(ctx, []int64{10}); err != nil || len(meta) != 1 {
		t.Fatalf("unexpected guest meta: %v, %v", meta, err)
	}
	if open, err := svc.ListCandidateOpenSessions(ctx, 10, 42); err != nil || len(open) != 1 {
		t.Fatalf("unexpected open sessions: %v, %v", open, err)
	}
	if idle, err := svc.ListCandidateIdleAgents(ctx, 10, 42); err != nil || len(idle) != 1 {
		t.Fatalf("unexpected idle agents: %v, %v", idle, err)
	}

	errBoom := errors.New("boom")
	errRepo := &sessionSupportStubRepo{
		guestMetaErr:   errBoom,
		outagesErr:     errBoom,
		spawnParamsErr: errBoom,
		openErr:        errBoom,
		idleErr:        errBoom,
	}
	errSvc := NewSessionService(nil, errRepo, nil, nil, "test")
	if _, err := errSvc.ListGuestMessageMeta(ctx, []int64{10}); !errors.Is(err, errBoom) {
		t.Fatalf("expected guest meta error, got %v", err)
	}
	if _, err := errSvc.ListActiveToolOutages(ctx, []int64{10}, now); !errors.Is(err, errBoom) {
		t.Fatalf("expected outages error, got %v", err)
	}
	if _, err := errSvc.RequestedSessionLevels(ctx, []int64{10}); !errors.Is(err, errBoom) {
		t.Fatalf("expected levels error, got %v", err)
	}
	if _, err := errSvc.ListCandidateOpenSessions(ctx, 10, 42); !errors.Is(err, errBoom) {
		t.Fatalf("expected open sessions error, got %v", err)
	}
	if _, err := errSvc.ListCandidateIdleAgents(ctx, 10, 42); !errors.Is(err, errBoom) {
		t.Fatalf("expected idle agents error, got %v", err)
	}
}

func TestGetServedWelcomeAuthzAndSuccess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	assertRefusal := func(err error, wantStatus int, wantCode apiv3.RefusalCode) {
		t.Helper()
		var ref *domain.Refusal
		if !errors.As(err, &ref) {
			t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
		}
		if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
			t.Fatalf("got status=%d code=%q, want status=%d code=%q", ref.HTTPStatus(), ref.Code, wantStatus, wantCode)
		}
	}

	svc := NewSessionService(nil, &sessionSupportStubRepo{ownerUserID: 10, servedWelcome: ports.ServedWelcomeRow{SessionID: 55, Tool: "codex", ServedAt: now}}, nil, nil, "test")

	_, err := svc.GetServedWelcome(ctx, domain.Actor{Kind: domain.ActorSession, SessionID: 12}, 55)
	assertRefusal(err, 403, "other_session")

	_, err = svc.GetServedWelcome(ctx, domain.Actor{Kind: domain.ActorOperator, UserID: 99}, 55)
	assertRefusal(err, 403, apiv3.CodeAccessDenied)

	notFoundOwnerSvc := NewSessionService(nil, &sessionSupportStubRepo{ownerErr: domain.ErrNotFound}, nil, nil, "test")
	_, err = notFoundOwnerSvc.GetServedWelcome(ctx, domain.Actor{Kind: domain.ActorOperator, UserID: 10}, 55)
	assertRefusal(err, 404, apiv3.CodeUnknownSession)

	notServedSvc := NewSessionService(nil, &sessionSupportStubRepo{ownerUserID: 10, servedErr: domain.ErrNotFound}, nil, nil, "test")
	_, err = notServedSvc.GetServedWelcome(ctx, domain.Actor{Kind: domain.ActorOperator, UserID: 10}, 55)
	assertRefusal(err, 404, "welcome_not_served")

	got, err := svc.GetServedWelcome(ctx, domain.Actor{Kind: domain.ActorSession, SessionID: 55}, 55)
	if err != nil || got.SessionID != 55 || got.Tool != "codex" {
		t.Fatalf("unexpected GetServedWelcome result: got=%+v err=%v", got, err)
	}
}

func TestGetUserDisplayNameGuardsAndPassThrough(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	emptyRepo := &sessionSupportStubRepo{userDisplayName: "Alice"}
	emptySvc := NewSessionService(nil, emptyRepo, nil, nil, "test")
	if name, err := emptySvc.GetUserDisplayName(ctx, 0); err != nil || name != "" || emptyRepo.userDisplayNameCalled {
		t.Fatalf("expected userID<=0 to skip repo, got name=%q err=%v called=%v", name, err, emptyRepo.userDisplayNameCalled)
	}

	got, err := emptySvc.GetUserDisplayName(ctx, 7)
	if err != nil || got != "Alice" || !emptyRepo.userDisplayNameCalled {
		t.Fatalf("expected Alice, got name=%q err=%v called=%v", got, err, emptyRepo.userDisplayNameCalled)
	}

	errBoom := errors.New("boom")
	errSvc := NewSessionService(nil, &sessionSupportStubRepo{userDisplayErr: errBoom}, nil, nil, "test")
	if _, err := errSvc.GetUserDisplayName(ctx, 7); !errors.Is(err, errBoom) {
		t.Fatalf("expected boom error, got %v", err)
	}
}
