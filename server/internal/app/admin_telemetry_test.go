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

type adminTelemetryFakeRepo struct {
	ports.AuthRepository
	createdFeedback ports.AgentFeedbackRow
	createErr       error
	listFeedback    []ports.AgentFeedbackRow
	listErr         error
	lastListLimit   int
	lastListStatus  string
	updatedFeedback ports.AgentFeedbackRow
	updateErr       error
	handoffs        ports.AdminHandoffsTelemetryRow
	handoffsErr     error
	arbitration     ports.AdminArbitrationTelemetryRow
	arbitrationErr  error
	feedbackTel     ports.AdminFeedbackTelemetryRow
	feedbackTelErr  error
	dbOK            bool
	incidents24h    int64
	consoleStats    ports.AdminConsoleSystemStatsRow
	consoleUsers    []ports.AdminConsoleUserRow
	consoleUsersErr error
	consoleOrgs     []ports.AdminConsoleOrgRow
	consoleOrgsErr  error
	consoleMachines []ports.AdminConsoleMachineRow
	consoleMachErr  error
}

func (f *adminTelemetryFakeRepo) CreateAgentFeedback(_ context.Context, p ports.CreateAgentFeedbackParams) (ports.AgentFeedbackRow, error) {
	if f.createErr != nil {
		return ports.AgentFeedbackRow{}, f.createErr
	}
	out := f.createdFeedback
	out.Category = p.Category
	out.Title = p.Title
	out.Detail = p.Detail
	out.Command = p.Command
	out.ActorHandle = p.ActorHandle
	return out, nil
}

func (f *adminTelemetryFakeRepo) ListAgentFeedback(_ context.Context, statusFilter string, limit int) ([]ports.AgentFeedbackRow, error) {
	f.lastListStatus = statusFilter
	f.lastListLimit = limit
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listFeedback, nil
}

func (f *adminTelemetryFakeRepo) UpdateAgentFeedback(context.Context, int64, *string, *string) (ports.AgentFeedbackRow, error) {
	if f.updateErr != nil {
		return ports.AgentFeedbackRow{}, f.updateErr
	}
	return f.updatedFeedback, nil
}

func (f *adminTelemetryFakeRepo) GetHandoffsTelemetry(context.Context, int) (ports.AdminHandoffsTelemetryRow, error) {
	return f.handoffs, f.handoffsErr
}
func (f *adminTelemetryFakeRepo) GetArbitrationTelemetry(context.Context, int) (ports.AdminArbitrationTelemetryRow, error) {
	return f.arbitration, f.arbitrationErr
}
func (f *adminTelemetryFakeRepo) GetFeedbackTelemetry(context.Context, int) (ports.AdminFeedbackTelemetryRow, error) {
	return f.feedbackTel, f.feedbackTelErr
}
func (f *adminTelemetryFakeRepo) GetTechnicalDBTelemetry(context.Context) (bool, int64) {
	return f.dbOK, f.incidents24h
}
func (f *adminTelemetryFakeRepo) GetAdminConsoleSystemStats(context.Context, time.Time) ports.AdminConsoleSystemStatsRow {
	return f.consoleStats
}
func (f *adminTelemetryFakeRepo) ListAdminConsoleUsers(context.Context) ([]ports.AdminConsoleUserRow, error) {
	return f.consoleUsers, f.consoleUsersErr
}
func (f *adminTelemetryFakeRepo) ListAdminConsoleOrganizations(context.Context) ([]ports.AdminConsoleOrgRow, error) {
	return f.consoleOrgs, f.consoleOrgsErr
}
func (f *adminTelemetryFakeRepo) ListAdminConsoleMachines(context.Context, time.Time) ([]ports.AdminConsoleMachineRow, error) {
	return f.consoleMachines, f.consoleMachErr
}

func assertAdminTelemetryRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected refusal %d/%s, got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("refusal = %d/%s, want %d/%s", ref.HTTPStatus(), ref.Code, wantStatus, wantCode)
	}
}

func newAdminTelemetryTestService(repo ports.AuthRepository) *AuthService {
	return NewAuthService(nil, repo, nil, nil, nil, ports.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)))
}

func TestAdminTelemetry_FeedbackValidationAndLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := &adminTelemetryFakeRepo{
		createdFeedback: ports.AgentFeedbackRow{ID: 7, Status: "open"},
		listFeedback:    []ports.AgentFeedbackRow{{ID: 7, Status: "open"}},
		updatedFeedback: ports.AgentFeedbackRow{ID: 7, Status: "triaged", TriageNote: "Planned"},
	}
	svc := newAdminTelemetryTestService(repo)

	badTID := int64(0)
	for _, tc := range []struct {
		name string
		in   CreateAgentFeedbackInput
	}{
		{"bad category", CreateAgentFeedbackInput{Category: "unknown", Title: "Title"}},
		{"empty title", CreateAgentFeedbackInput{Category: "bug", Title: "   "}},
		{"long title", CreateAgentFeedbackInput{Category: "bug", Title: strings.Repeat("a", 201)}},
		{"long detail", CreateAgentFeedbackInput{Category: "bug", Title: "ok", Detail: strings.Repeat("d", 4001)}},
		{"long command", CreateAgentFeedbackInput{Category: "bug", Title: "ok", Command: strings.Repeat("c", 121)}},
		{"non-positive thread_id", CreateAgentFeedbackInput{Category: "bug", Title: "ok", ThreadID: &badTID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateAgentFeedback(ctx, tc.in)
			assertAdminTelemetryRefusal(t, err, 422, apiv3.CodeInvalidField)
		})
	}

	created, err := svc.CreateAgentFeedback(ctx, CreateAgentFeedbackInput{
		ActorHandle: "worker@host",
		Category:    "  FRICTION ",
		Title:       "  Clarify help text  ",
		Detail:      "Details",
		Command:     "agora spawn",
	})
	if err != nil || created.ID != 7 || created.Category != "friction" || created.Title != "Clarify help text" {
		t.Fatalf("unexpected created feedback: row=%+v err=%v", created, err)
	}

	_, err = svc.ListAgentFeedback(ctx, "bogus", "")
	assertAdminTelemetryRefusal(t, err, 422, apiv3.CodeInvalidField)
	_, err = svc.ListAgentFeedback(ctx, "open", "0")
	assertAdminTelemetryRefusal(t, err, 422, apiv3.CodeInvalidField)
	listed, err := svc.ListAgentFeedback(ctx, " OPEN ", "999")
	if err != nil || len(listed) != 1 || repo.lastListStatus != "open" || repo.lastListLimit != 200 {
		t.Fatalf("unexpected list result: len=%d status=%q limit=%d err=%v", len(listed), repo.lastListStatus, repo.lastListLimit, err)
	}

	badStatus := "bogus"
	longNote := strings.Repeat("n", 1001)
	_, err = svc.UpdateAgentFeedback(ctx, UpdateAgentFeedbackInput{ID: 7})
	assertAdminTelemetryRefusal(t, err, 422, apiv3.CodeInvalidField)
	_, err = svc.UpdateAgentFeedback(ctx, UpdateAgentFeedbackInput{ID: 7, Status: &badStatus})
	assertAdminTelemetryRefusal(t, err, 422, apiv3.CodeInvalidField)
	_, err = svc.UpdateAgentFeedback(ctx, UpdateAgentFeedbackInput{ID: 7, TriageNote: &longNote})
	assertAdminTelemetryRefusal(t, err, 422, apiv3.CodeInvalidField)

	repo.updateErr = domain.ErrNotFound
	goodStatus := "triaged"
	_, err = svc.UpdateAgentFeedback(ctx, UpdateAgentFeedbackInput{ID: 999, Status: &goodStatus})
	assertAdminTelemetryRefusal(t, err, 404, apiv3.CodeNotFound)

	repo.updateErr = nil
	updated, err := svc.UpdateAgentFeedback(ctx, UpdateAgentFeedbackInput{ID: 7, Status: &goodStatus})
	if err != nil || updated.Status != "triaged" {
		t.Fatalf("unexpected updated feedback: row=%+v err=%v", updated, err)
	}
}

func TestAdminTelemetry_GracefulDefaultsAndHappyPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	nilSvc := newAdminTelemetryTestService(nil)
	if h := nilSvc.GetHandoffsTelemetry(ctx, 20); h.Recent == nil || h.Total != 0 {
		t.Fatalf("unexpected nil-repo handoffs: %+v", h)
	}
	if a := nilSvc.GetArbitrationTelemetry(ctx, 30); a.ByKind == nil || a.ByTool == nil || a.Recent == nil {
		t.Fatalf("unexpected nil-repo arbitration: %+v", a)
	}
	if fb := nilSvc.GetFeedbackTelemetry(ctx, 20); fb.Recent == nil || fb.TotalCount != 0 {
		t.Fatalf("unexpected nil-repo feedback: %+v", fb)
	}
	if dbOK, inc := nilSvc.GetTechnicalDBTelemetry(ctx); dbOK || inc != 0 {
		t.Fatalf("unexpected nil-repo technical: dbOK=%v inc=%d", dbOK, inc)
	}
	if ov := nilSvc.GetAdminConsoleOverview(ctx, now, now.Add(-90*time.Second)); ov.Users == nil || ov.Organizations == nil || ov.Machines == nil {
		t.Fatalf("unexpected nil-repo overview: %+v", ov)
	}

	repo := &adminTelemetryFakeRepo{
		handoffs: ports.AdminHandoffsTelemetryRow{Total: 3, Done: 1, AvgCompletionS: 12.3456},
		arbitration: ports.AdminArbitrationTelemetryRow{
			Total:  2,
			ByKind: []ports.AdminArbitrationCountRow{{Key: "spawn", Count: 2}},
		},
		feedbackTel:     ports.AdminFeedbackTelemetryRow{OpenCount: 1, TotalCount: 2},
		dbOK:            true,
		incidents24h:    4,
		consoleStats:    ports.AdminConsoleSystemStatsRow{DBOK: true, ActiveSessions: 5},
		consoleUsersErr: errors.New("boom"),
		consoleOrgs:     []ports.AdminConsoleOrgRow{{ID: 1, Name: "Acme"}},
	}
	svc := newAdminTelemetryTestService(repo)
	if h := svc.GetHandoffsTelemetry(ctx, 20); h.AvgCompletionS != 12.35 || h.Recent == nil {
		t.Fatalf("unexpected handoffs: %+v", h)
	}
	if a := svc.GetArbitrationTelemetry(ctx, 30); a.Total != 2 || a.ByTool == nil || a.Recent == nil {
		t.Fatalf("unexpected arbitration: %+v", a)
	}
	if fb := svc.GetFeedbackTelemetry(ctx, 20); fb.OpenCount != 1 || fb.Recent == nil {
		t.Fatalf("unexpected feedback telemetry: %+v", fb)
	}
	if dbOK, inc := svc.GetTechnicalDBTelemetry(ctx); !dbOK || inc != 4 {
		t.Fatalf("unexpected technical telemetry: dbOK=%v inc=%d", dbOK, inc)
	}
	ov := svc.GetAdminConsoleOverview(ctx, now, now.Add(-90*time.Second))
	if !ov.System.DBOK || ov.System.ActiveSessions != 5 || len(ov.Users) != 0 || len(ov.Organizations) != 1 || ov.Machines == nil {
		t.Fatalf("unexpected console overview: %+v", ov)
	}
}
