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

type stubUIAvailabilitiesReadRepo struct {
	ports.UIRepository
	byIDRow        ports.UIAvailabilityRow
	byIDErr        error
	listRows       []ports.UIAvailabilityRow
	scopeRow       ports.UIAvailabilityScopeRow
	scopeErr       error
	takeRows       []ports.UIAnnouncementTakeRow
	annRows        []ports.UIAnnouncementRow
	membershipView ports.UITeamMembershipView
	membershipErr  error
	teamAgentRows  []ports.UITeamAgentRow
}

var _ ports.UIAvailabilitiesReadRepository = (*stubUIAvailabilitiesReadRepo)(nil)

func (s *stubUIAvailabilitiesReadRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return s.byIDRow, s.byIDErr
}
func (s *stubUIAvailabilitiesReadRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return s.listRows, nil
}
func (s *stubUIAvailabilitiesReadRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return s.scopeRow, s.scopeErr
}
func (s *stubUIAvailabilitiesReadRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return s.takeRows, nil
}
func (s *stubUIAvailabilitiesReadRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return s.annRows, nil
}
func (s *stubUIAvailabilitiesReadRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return s.membershipView, s.membershipErr
}
func (s *stubUIAvailabilitiesReadRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return s.teamAgentRows, nil
}

func assertAvailReadRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected refusal %d/%s, got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("got refusal %d/%s, want %d/%s", ref.HTTPStatus(), ref.Code, wantStatus, wantCode)
	}
}

func TestGetAndListAvailabilities(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(2 * time.Hour)
	past := now.Add(-2 * time.Hour)
	ctx := context.Background()

	repo := &stubUIAvailabilitiesReadRepo{byIDErr: domain.ErrNotFound}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	_, err := svc.GetAvailabilityView(ctx, 1, 42, now)
	assertAvailReadRefusal(t, err, 404, apiv3.CodeNotFound)

	repo.byIDErr = nil
	repo.byIDRow = ports.UIAvailabilityRow{
		ID: 42, AgentID: 7, AgentName: "agent-a", MachineName: "box-1",
		TeamID: 10, TeamName: "Core", OrgName: "Acme",
		Direction: "both", ExpiresAt: &future, GrantedAt: now,
	}
	item, err := svc.GetAvailabilityView(ctx, 1, 42, now)
	if err != nil || !item.Active || item.ID != 42 {
		t.Fatalf("GetAvailabilityView active: got (%+v, %v)", item, err)
	}

	repo.byIDRow.ExpiresAt = &past
	expired, err := svc.GetAvailabilityView(ctx, 1, 42, now)
	if err != nil || expired.Active {
		t.Fatalf("GetAvailabilityView expired: got (%+v, %v)", expired, err)
	}

	repo.listRows = []ports.UIAvailabilityRow{
		{ID: 1, AgentID: 7, Direction: "listen", ExpiresAt: nil, GrantedAt: now},
		{ID: 2, AgentID: 8, Direction: "open", ExpiresAt: &past, GrantedAt: now},
	}
	list, err := svc.ListAvailabilities(ctx, 1)
	if err != nil || len(list) != 2 || !list[0].Active || list[1].Active {
		t.Fatalf("ListAvailabilities: got (%+v, %v)", list, err)
	}
}

func TestGetAvailabilityActivity(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	repo := &stubUIAvailabilitiesReadRepo{scopeErr: domain.ErrNotFound}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	_, err := svc.GetAvailabilityActivity(ctx, 1, 10, nil)
	assertAvailReadRefusal(t, err, 404, apiv3.CodeNotFound)

	myAgent := int64(5)
	foreignAuthor := int64(9)
	foreignOwner := "Bob"
	myOwner := "Alice"
	customReason := "handoff_done"
	liaisonThread := int64(88)
	t1 := now.Add(1 * time.Minute)
	t2 := now.Add(2 * time.Minute)

	repo.scopeErr = nil
	repo.scopeRow = ports.UIAvailabilityScopeRow{AgentID: myAgent, TeamID: 10, TeamName: "Core", OrgName: "Acme"}
	repo.annRows = []ports.UIAnnouncementRow{
		{MessageID: 101, ThreadID: 20, Subject: "Open", AuthorAgent: &myAgent, AuthorOwnerID: 1, AuthorType: "claude", AuthorName: "my-bot", AuthorOwner: &myOwner, CreatedAt: now},
		{MessageID: 102, ThreadID: 21, Subject: "TieA", AuthorAgent: &myAgent, AuthorOwnerID: 1, AuthorType: "claude", AuthorName: "my-bot", AuthorOwner: &myOwner, CreatedAt: t1},
		{MessageID: 103, ThreadID: 22, Subject: "TieB", AuthorAgent: &foreignAuthor, AuthorOwnerID: 2, AuthorType: "codex", AuthorName: "secret-bot", AuthorOwner: &foreignOwner, CreatedAt: now, Excerpt: "  hi  "},
		{MessageID: 104, ThreadID: 23, Subject: "Taken", AuthorAgent: &foreignAuthor, AuthorOwnerID: 2, AuthorType: "codex", AuthorName: "secret-bot", AuthorOwner: &foreignOwner, CreatedAt: now},
	}
	repo.takeRows = []ports.UIAnnouncementTakeRow{
		{MessageID: 102, AgentID: 8, OwnerUserID: 2, AgentType: "gemini", TakenAt: now, ReleasedAt: &t2, ReleasedReason: &customReason, AgentName: "foreign-taker", OwnerName: &foreignOwner},
		{MessageID: 103, AgentID: myAgent, OwnerUserID: 1, AgentType: "claude", TakenAt: t2, AgentName: "my-bot", OwnerName: &myOwner, LiaisonThreadID: &liaisonThread},
		{MessageID: 104, AgentID: myAgent, OwnerUserID: 1, AgentType: "claude", TakenAt: t1, ReleasedAt: &t1, AgentName: "my-bot", OwnerName: &myOwner},
	}

	res, err := svc.GetAvailabilityActivity(ctx, 1, 10, func(_ context.Context, ids []int64) map[int64]domain.PublicAgentName {
		return map[int64]domain.PublicAgentName{
			foreignAuthor: {Name: "codex@bob", Source: "alias"},
		}
	})
	if err != nil {
		t.Fatalf("GetAvailabilityActivity err: %v", err)
	}
	if len(res.Items) != 4 {
		t.Fatalf("expected 4 items, got %d", len(res.Items))
	}
	if res.Items[0].MessageID != 103 || res.Items[0].Role != "taker" || res.Items[0].State != "taken" || res.Items[0].ThreadID != liaisonThread {
		t.Fatalf("unexpected first item (tie-break): %+v", res.Items[0])
	}
	if res.Items[0].Author.Name != "codex@bob" || res.Items[0].Author.PublicNameSource != "alias" {
		t.Fatalf("expected resolved foreign author name, got %+v", res.Items[0].Author)
	}
	if res.Items[1].MessageID != 102 || res.Items[1].State != customReason || res.Items[1].Taker == nil || res.Items[1].Taker.PublicNameSource == "" {
		t.Fatalf("unexpected second item (fallback taker mask): %+v", res.Items[1])
	}
	if res.Items[2].MessageID != 104 || res.Items[2].State != "released" {
		t.Fatalf("unexpected third item: %+v", res.Items[2])
	}
	if res.Items[3].MessageID != 101 || res.Items[3].State != "open" || res.Items[3].Role != "announcer" {
		t.Fatalf("unexpected fourth item: %+v", res.Items[3])
	}
}

func TestListTeamAgents(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	repo := &stubUIAvailabilitiesReadRepo{membershipErr: domain.ErrNotFound}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	_, err := svc.ListTeamAgents(ctx, 1, 10, nil)
	assertAvailReadRefusal(t, err, 404, apiv3.CodeUnknownTeam)

	sid := int64(55)
	repo.membershipErr = nil
	repo.membershipView = ports.UITeamMembershipView{TeamName: "Core", OrgName: "Acme"}
	repo.teamAgentRows = []ports.UITeamAgentRow{
		{AvailabilityID: 11, AgentID: 5, OwnerUserID: 1, AgentName: "mine", AgentType: "claude", OwnerLogin: "alice", OwnerName: "Alice", Direction: "both", LiaisonSessionID: &sid},
		{AvailabilityID: 12, AgentID: 9, OwnerUserID: 2, AgentName: "secret", AgentType: "codex", OwnerLogin: "bob", OwnerName: "", Direction: "listen", LiaisonSessionID: &sid},
	}

	res, err := svc.ListTeamAgents(ctx, 1, 10, nil)
	if err != nil {
		t.Fatalf("ListTeamAgents err: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(res.Items))
	}
	if res.Items[0].Ref != "dispo:11" || !res.Items[0].IsMine || !res.Items[0].Listening || !res.Items[0].Opening || res.Items[0].PublicNameSource != "" {
		t.Fatalf("unexpected own agent item: %+v", res.Items[0])
	}
	if res.Items[1].Ref != "dispo:12" || res.Items[1].IsMine || !res.Items[1].Listening || res.Items[1].Opening || res.Items[1].Name == "secret" || res.Items[1].PublicNameSource == "" {
		t.Fatalf("unexpected foreign agent item: %+v", res.Items[1])
	}
}
