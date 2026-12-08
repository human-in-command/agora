package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type handoffHTTPStubOrchRepo struct {
	ports.OrchestrationRepository
	handoff       domain.Handoff
	hasHandoff    bool
	createdAction domain.Action
	breadcrumbs   []string
	installations []domain.Installation
	accounts      []domain.ToolAccount
	quotas        []domain.QuotaWindow
}

func (r *handoffHTTPStubOrchRepo) CreateHandoff(_ context.Context, h domain.Handoff) (domain.Handoff, error) {
	h.ID = 42
	r.handoff = h
	r.hasHandoff = true
	return h, nil
}

func (r *handoffHTTPStubOrchRepo) GetActiveHandoffBySession(_ context.Context, sessionID int64) (domain.Handoff, error) {
	if !r.hasHandoff || r.handoff.SessionID != sessionID {
		return domain.Handoff{}, domain.ErrNotFound
	}
	return r.handoff, nil
}

func (r *handoffHTTPStubOrchRepo) UpdateHandoffNoteAndLaunch(_ context.Context, _ int64, note string, actionID int64, depositedAt time.Time) (domain.Handoff, error) {
	r.handoff.State = domain.HandoffStateLaunch
	r.handoff.HandoffNote = note
	r.handoff.ActionID = &actionID
	r.handoff.DepositedAt = &depositedAt
	return r.handoff, nil
}

func (r *handoffHTTPStubOrchRepo) CreateAction(_ context.Context, a domain.Action) (domain.Action, error) {
	a.ID = 77
	r.createdAction = a
	return a, nil
}

func (r *handoffHTTPStubOrchRepo) FindInstallationByMachineAndTool(_ context.Context, _ int64, _ string) (domain.Installation, error) {
	return domain.Installation{}, domain.ErrNotFound
}

func (r *handoffHTTPStubOrchRepo) ListInstallationsByMachine(_ context.Context, _ int64) ([]domain.Installation, error) {
	return r.installations, nil
}

func (r *handoffHTTPStubOrchRepo) ListToolAccountsByOwner(_ context.Context, _ int64) ([]domain.ToolAccount, error) {
	return r.accounts, nil
}

func (r *handoffHTTPStubOrchRepo) ListQuotasByOwner(_ context.Context, _ int64) ([]domain.QuotaWindow, error) {
	return r.quotas, nil
}

func (r *handoffHTTPStubOrchRepo) InsertSessionBreadcrumb(_ context.Context, _ int64, _ *int64, _ string, line string, _ time.Time) (int64, error) {
	r.breadcrumbs = append(r.breadcrumbs, line)
	return int64(len(r.breadcrumbs)), nil
}

func TestHandleRequestHandoffWithLevelAndDepositReminder(t *testing.T) {
	now := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
	sessRepo := &f1StubSessionRepo{
		sess: domain.SessionDetail{
			Session: domain.Session{
				ID:      101,
				AgentID: 10,
				Code:    "abcde",
				Adapter: "claude",
				CWD:     "/repo",
			},
			AgentName:   "dev",
			AgentType:   "claude-code",
			Repo:        "agora",
			MachineID:   1,
			MachineName: "box",
			OwnerUserID: 7,
		},
	}
	u10 := 10.0
	orchRepo := &handoffHTTPStubOrchRepo{
		accounts: []domain.ToolAccount{
			{ID: 1, OwnerUserID: 7, Provider: "google", Label: "Google", Type: "subscription"},
		},
		quotas: []domain.QuotaWindow{
			{ToolAccountID: 1, Scope: "", WindowName: "5h", Utilization: &u10, MeasuredAt: now},
		},
		installations: []domain.Installation{
			{ID: 5, MachineID: 1, Tool: "gemini", Version: "1.0.0"},
		},
	}
	orchSvc := app.NewOrchestrationService(f1StubTxManager{}, orchRepo, nil, sessRepo, nil, &f1RecordingBus{}, f1StubClock{now: now})
	rt := &Router{deps: Dependencies{Orchestration: orchSvc, Clock: f1StubClock{now: now}}}

	// 1. POST /api/v3/sessions/101/handoffs with level="coordinator"
	reqBody := bytes.NewBufferString(`{"level":"coordinator"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v3/sessions/101/handoffs", reqBody)
	req.SetPathValue("session_id", "101")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7, UserLogin: "owner", PlatformAdmin: true}
	req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, actor))
	rec := httptest.NewRecorder()
	rt.handleRequestHandoff(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("POST handoffs status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var pMap map[string]any
	_ = json.Unmarshal(orchRepo.handoff.Parameters, &pMap)
	if lvl, _ := pMap["level"].(string); lvl != "coordinator" {
		t.Fatalf("stored handoff level = %q, want coordinator", lvl)
	}
	if tool, _ := pMap["tool"].(string); tool != "gemini" {
		t.Fatalf("arbitrated tool = %q, want gemini", tool)
	}

	// 2. POST /api/v3/sessions/101/handoff-note without continuity headings -> 200 OK with reminder!
	depBody := bytes.NewBufferString(`{"note":"## In progress\nStill working on tests."}`)
	depReq := httptest.NewRequest(http.MethodPost, "/api/v3/sessions/101/handoff-note", depBody)
	depReq.SetPathValue("session_id", "101")
	sessActor := domain.Actor{Kind: domain.ActorSession, UserID: 7, AgentID: 10, SessionID: 101, AgentName: "dev", MachineName: "box"}
	depReq = depReq.WithContext(context.WithValue(depReq.Context(), actorContextKey{}, sessActor))
	depRec := httptest.NewRecorder()
	rt.handleDepositHandoffNote(depRec, depReq)

	if depRec.Code != http.StatusOK {
		t.Fatalf("POST handoff-note status = %d, want 200 (must never block/422): %s", depRec.Code, depRec.Body.String())
	}
	var depResp map[string]any
	if err := json.Unmarshal(depRec.Body.Bytes(), &depResp); err != nil {
		t.Fatalf("decode deposit response: %v", err)
	}
	rem, _ := depResp["reminder"].(string)
	if rem == "" || !strings.Contains(rem, "My role and posture") || !strings.Contains(rem, "agora help handoff-note") {
		t.Fatalf("expected non-blocking reminder in JSON response, got %+v", depResp)
	}
	line, _ := depResp["line"].(string)
	if !strings.Contains(line, rem) {
		t.Fatalf("expected reminder appended to line, got %q", line)
	}
}
