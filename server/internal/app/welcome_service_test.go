package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type welcomeTestClock struct{ now time.Time }

func (c welcomeTestClock) Now() time.Time { return c.now }

type welcomeMockSessionRepo struct {
	ports.SessionRepository

	detail        domain.SessionDetail
	extras        ports.WelcomeSessionExtras
	instCaps      []byte
	launchAct     *ports.WelcomeLaunchAction
	invitations   []domain.WelcomeInvitation
	openThreads   []ports.WelcomeOpenThreadRow
	requests      []domain.WelcomeRequestItem
	reqTotal      int
	breadcrumbs   []domain.WelcomeBreadcrumbItem
	bcTotal       int
	inboxPending  int
	ownerHuman    domain.WelcomeAskHuman
	repoInput     *domain.WelcomeRepoInput
	sharedThreads []int64

	lastBriefExclude map[int64]int64
	lastReqMode      string
	lastBCMode       string
}

func (m *welcomeMockSessionRepo) GetSessionByID(_ context.Context, id int64) (domain.SessionDetail, error) {
	if id != m.detail.ID {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	return m.detail, nil
}

// Implement ports.WelcomeRepository.
func (m *welcomeMockSessionRepo) GetWelcomeSessionExtras(context.Context, int64) (ports.WelcomeSessionExtras, error) {
	return m.extras, nil
}
func (m *welcomeMockSessionRepo) GetInstallationCapabilities(context.Context, int64, string) ([]byte, error) {
	return m.instCaps, nil
}
func (m *welcomeMockSessionRepo) GetAttachedLaunchAction(context.Context, int64, int64) (*ports.WelcomeLaunchAction, error) {
	return m.launchAct, nil
}
func (m *welcomeMockSessionRepo) ListAcceptedInvitations(context.Context, int64) ([]domain.WelcomeInvitation, error) {
	return m.invitations, nil
}
func (m *welcomeMockSessionRepo) ListWelcomeOpenThreads(_ context.Context, _, _ int64, _ int, briefExclude map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	m.lastBriefExclude = briefExclude
	return m.openThreads, nil
}
func (m *welcomeMockSessionRepo) ListAndMarkWelcomeRequests(_ context.Context, _, _ int64, _ int, mode string, _ time.Time) ([]domain.WelcomeRequestItem, int, error) {
	m.lastReqMode = mode
	return m.requests, m.reqTotal, nil
}
func (m *welcomeMockSessionRepo) ListAndMarkWelcomeBreadcrumbs(_ context.Context, _, _ int64, _ int, mode string, _ time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	m.lastBCMode = mode
	return m.breadcrumbs, m.bcTotal, nil
}
func (m *welcomeMockSessionRepo) CountInboxPending(context.Context, int64, int64, time.Time) (int, error) {
	return m.inboxPending, nil
}
func (m *welcomeMockSessionRepo) GetOwnerHuman(context.Context, int64) (domain.WelcomeAskHuman, error) {
	return m.ownerHuman, nil
}
func (m *welcomeMockSessionRepo) GetWelcomeRepositoryInput(context.Context, int64, int64, *int64, string, string) (*domain.WelcomeRepoInput, error) {
	return m.repoInput, nil
}
func (m *welcomeMockSessionRepo) ListSharedExternalThreads(context.Context, int64, int64, int64, time.Time) ([]int64, error) {
	return m.sharedThreads, nil
}
func (m *welcomeMockSessionRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}
func (m *welcomeMockSessionRepo) ClaimAgentNews(context.Context, int64, int) (int, bool, error) {
	return 0, false, nil
}

func TestWelcomeServiceFullAssembly(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	deliv := "connector"
	delivAt := now.Add(-10 * time.Second)
	originTID := int64(55)
	humanHandle := "owner@agora"
	humanName := "Owner"

	repo := &welcomeMockSessionRepo{
		detail: domain.SessionDetail{
			Session: domain.Session{
				ID:        7,
				AgentID:   11,
				Code:      "k9m2p",
				Role:      "Worker",
				Adapter:   "claude-code",
				WakeMode:  "push",
				StartedAt: now.Add(-5 * time.Minute),
				CWD:       "/home/dev/projects/demo",
			},
			AgentName:   "claude",
			AgentType:   "claude-code",
			Repo:        "demo",
			MachineID:   3,
			MachineName: "workstation",
			OwnerUserID: 1,
		},
		extras: ports.WelcomeSessionExtras{
			Deliverer:     &deliv,
			DelivererAt:   &delivAt,
			MachineSystem: []byte(`{"os":"linux"}`),
		},
		instCaps: []byte(`{
			"gaps": [{"instruction":"Never push","reading":"Follow Agora brief","when":"launched"}],
			"stale": [{"kind":"skill","path":"/home/dev/.claude/skills/legacy.md","reasons":["v1"]}]
		}`),
		launchAct: &ports.WelcomeLaunchAction{
			ActionID:        123,
			RequesterHandle: "lead@workstation",
			OriginThreadID:  &originTID,
			OriginSubject:   "Sprint task",
			IsParticipant:   true,
			Parameters:      []byte(`{"brief_msg": 999, "model": "claude-sonnet-4-5", "model_source": "requested"}`),
		},
		openThreads: []ports.WelcomeOpenThreadRow{
			{
				ID:             55,
				Subject:        "Sprint task",
				Type:           "closed",
				LastActivityAt: now.Add(-5 * time.Minute),
				Unreceived:     1,
			},
		},
		requests: []domain.WelcomeRequestItem{
			{ID: 800, Thread: domain.WelcomeRequestThread{ID: 55, Subject: "Sprint task"}, From: "lead@workstation", Ago: "3 min ago", State: "received"},
		},
		reqTotal: 1,
		breadcrumbs: []domain.WelcomeBreadcrumbItem{
			{ID: 300, Kind: "signal", Line: "Ping in #55", CreatedAt: now.Add(-1 * time.Minute)},
		},
		bcTotal:      1,
		inboxPending: 2,
		ownerHuman:   domain.WelcomeAskHuman{Handle: &humanHandle, Name: &humanName},
		repoInput: &domain.WelcomeRepoInput{
			ID: 4, DisplayName: "demo", Status: "active", CurrentVersion: 0,
		},
		sharedThreads: []int64{55},
	}

	svc := NewSessionService(nil, repo, nil, welcomeTestClock{now: now}, "test")
	actor := domain.Actor{
		Kind:      domain.ActorSession,
		SessionID: 7,
		MachineID: 3,
	}

	sheet, err := svc.GetWelcomeWithOptions(context.Background(), actor, 7, WelcomeOptions{
		Access:  "command",
		BaseURL: "https://agora.example.test",
	})
	if err != nil {
		t.Fatalf("GetWelcomeWithOptions error: %v", err)
	}
	if repo.lastBriefExclude[55] != 999 {
		t.Errorf("expected brief message 999 excluded for thread 55, got %+v", repo.lastBriefExclude)
	}
	if repo.lastReqMode != "push" || repo.lastBCMode != "push" {
		t.Errorf("expected effective mode push when deliverer is fresh, got req=%q bc=%q", repo.lastReqMode, repo.lastBCMode)
	}
	if sheet.Data.Birth.Kind != "launched" {
		t.Errorf("expected birth kind launched, got %q", sheet.Data.Birth.Kind)
	}
	if len(sheet.Data.Gaps.Items) != 1 {
		t.Errorf("expected 1 gap item, got %d", len(sheet.Data.Gaps.Items))
	}
	if len(sheet.Data.Stale) != 1 {
		t.Errorf("expected 1 stale item, got %d", len(sheet.Data.Stale))
	}
	if sheet.Data.Repository == nil || sheet.Data.Repository.Question == nil || sheet.Data.Repository.Question.Kind != "missing_sheet" {
		t.Errorf("expected missing_sheet repository question, got %+v", sheet.Data.Repository)
	}
	if !strings.Contains(sheet.Text, "Origin: spawned by lead@workstation") {
		t.Errorf("expected rendered birth line, got:\n%s", sheet.Text)
	}
	if !strings.Contains(sheet.Text, "Internal project directory (#55):") {
		t.Errorf("expected external confidentiality notice, got:\n%s", sheet.Text)
	}

	// Foreign session refusal.
	foreignActor := domain.Actor{Kind: domain.ActorSession, SessionID: 999, MachineID: 3}
	if _, err := svc.GetWelcomeWithOptions(context.Background(), foreignActor, 7, WelcomeOptions{}); err == nil {
		t.Fatalf("expected foreign session refusal")
	}
}
