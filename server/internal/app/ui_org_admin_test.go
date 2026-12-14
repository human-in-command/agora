package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type stubUIOrgAdminRepo struct {
	ports.UIRepository
	rights           ports.UIOrgRights
	platformAdmin    bool
	createOrgErr     error
	createOrgResult  ports.CreateOrganizationTxResult
	lastCreateOrg    ports.CreateOrganizationTxParams
	renameOrgErr     error
	lastRenameOrg    ports.RenameOrganizationTxParams
	teamBelongs      bool
	createInvID      int64
	lastCreateInv    ports.CreateInvitationTxParams
	revokeRow        ports.RevokeInvitationRow
	revokeNotFound   bool
	createTeamID     int64
	createTeamErr    error
	teamSummary      ports.UITeamSummary
	teamSummaryErr   error
	deleteTeamResult ports.DeleteTeamTxResult
}

var _ ports.UIOrgAdminRepository = (*stubUIOrgAdminRepo)(nil)

func (s *stubUIOrgAdminRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return s.rights, nil
}
func (s *stubUIOrgAdminRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return s.platformAdmin, nil
}
func (s *stubUIOrgAdminRepo) CreateOrganizationTx(_ context.Context, p ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	s.lastCreateOrg = p
	return s.createOrgResult, s.createOrgErr
}
func (s *stubUIOrgAdminRepo) RenameOrganizationTx(_ context.Context, p ports.RenameOrganizationTxParams) error {
	s.lastRenameOrg = p
	return s.renameOrgErr
}
func (s *stubUIOrgAdminRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return s.teamBelongs, nil
}
func (s *stubUIOrgAdminRepo) CreateInvitationTx(_ context.Context, p ports.CreateInvitationTxParams) (int64, error) {
	s.lastCreateInv = p
	return s.createInvID, nil
}
func (s *stubUIOrgAdminRepo) RevokeInvitationTx(_ context.Context, _, _, _ int64, _ time.Time, checkAllowed func(ports.RevokeInvitationRow) error) error {
	if s.revokeNotFound {
		return domain.ErrNotFound
	}
	return checkAllowed(s.revokeRow)
}
func (s *stubUIOrgAdminRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return s.createTeamID, s.createTeamErr
}
func (s *stubUIOrgAdminRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return s.teamSummary, s.teamSummaryErr
}
func (s *stubUIOrgAdminRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return s.deleteTeamResult, nil
}

func TestCreateAndRenameOrganization(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	repo := &stubUIOrgAdminRepo{
		platformAdmin:   false,
		createOrgResult: ports.CreateOrganizationTxResult{OrgID: 10, DefaultTeamID: 20},
	}
	svc := NewUIService(repo, clk, "test")

	_, err := svc.CreateOrganization(ctx, 1, "   ")
	assertInvitationRefusal(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.CreateOrganization(ctx, 1, "Acme")
	assertInvitationRefusal(t, err, 403, apiv3.CodeNotPlatformAdmin)

	repo.platformAdmin = true
	repo.createOrgErr = ports.ErrOrgNameTaken
	_, err = svc.CreateOrganization(ctx, 1, "Acme")
	assertInvitationRefusal(t, err, 409, apiv3.CodeNameTaken)

	repo.createOrgErr = nil
	res, err := svc.CreateOrganization(ctx, 1, "  Acme  ")
	if err != nil {
		t.Fatalf("CreateOrganization error: %v", err)
	}
	if res.ID != 10 || res.DefaultTeamID != 20 || res.Name != "Acme" || repo.lastCreateOrg.DefaultTeamName != "Général" {
		t.Fatalf("unexpected CreateOrganization result: %+v (tx=%+v)", res, repo.lastCreateOrg)
	}

	_, err = svc.RenameOrganization(ctx, 1, 10, "Beta")
	assertInvitationRefusal(t, err, 404, apiv3.CodeUnknownOrganization)

	repo.rights = ports.UIOrgRights{OrgExists: true, OrgName: "Acme", Role: "member"}
	_, err = svc.RenameOrganization(ctx, 1, 10, "Beta")
	assertInvitationRefusal(t, err, 403, apiv3.CodeNotOrganizationAdmin)

	repo.rights.Role = "admin"
	repo.renameOrgErr = ports.ErrOrgNameTaken
	_, err = svc.RenameOrganization(ctx, 1, 10, "Beta")
	assertInvitationRefusal(t, err, 409, apiv3.CodeNameTaken)

	repo.renameOrgErr = nil
	gotName, err := svc.RenameOrganization(ctx, 1, 10, "  Beta  ")
	if err != nil || gotName != "Beta" || repo.lastRenameOrg.OldName != "Acme" {
		t.Fatalf("RenameOrganization = (%q, %v), want (Beta, nil)", gotName, err)
	}
}

func TestCreateAndRevokeInvitation(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	teamID := int64(42)
	badEmail := "not-an-email"
	goodEmail := "User@Example.COM"
	repo := &stubUIOrgAdminRepo{
		rights:      ports.UIOrgRights{OrgExists: true, Role: "admin"},
		createInvID: 7,
	}
	svc := NewUIService(repo, clk, "test")

	_, err := svc.CreateInvitation(ctx, UICreateInvitationInput{ActorUserID: 1, OrgID: 10, Role: "superuser"})
	assertInvitationRefusal(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.CreateInvitation(ctx, UICreateInvitationInput{ActorUserID: 1, OrgID: 10, Email: &badEmail})
	assertInvitationRefusal(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.CreateInvitation(ctx, UICreateInvitationInput{ActorUserID: 1, OrgID: 10, Role: "owner"})
	assertInvitationRefusal(t, err, 403, apiv3.CodeRoleTooHigh)

	_, err = svc.CreateInvitation(ctx, UICreateInvitationInput{ActorUserID: 1, OrgID: 10, Role: "member", TeamID: &teamID})
	assertInvitationRefusal(t, err, 404, apiv3.CodeUnknownTeam)

	repo.teamBelongs = true
	res, err := svc.CreateInvitation(ctx, UICreateInvitationInput{
		ActorUserID: 1,
		OrgID:       10,
		TeamID:      &teamID,
		Email:       &goodEmail,
	})
	if err != nil {
		t.Fatalf("CreateInvitation error: %v", err)
	}
	if res.ID != 7 || res.Role != "member" || len(strings.Split(res.Code, "-")) != 4 || !res.ExpiresAt.Equal(now.Add(72*time.Hour)) {
		t.Fatalf("unexpected CreateInvitation result: %+v", res)
	}

	repo.revokeNotFound = true
	_, err = svc.RevokeInvitation(ctx, 1, 10, 7)
	assertInvitationRefusal(t, err, 404, apiv3.CodeUnknownInvitation)

	repo.revokeNotFound = false
	repo.rights = ports.UIOrgRights{OrgExists: true, PlatformAdmin: true, Role: ""}
	repo.revokeRow = ports.RevokeInvitationRow{CreatedByUserID: 2, ExpiresAt: now.Add(time.Hour)}
	_, err = svc.RevokeInvitation(ctx, 1, 10, 7)
	assertInvitationRefusal(t, err, 403, apiv3.CodeNotOrganizationAdmin)

	repo.revokeRow.CreatedByUserID = 1
	revokedAt, err := svc.RevokeInvitation(ctx, 1, 10, 7)
	if err != nil || !revokedAt.Equal(now) {
		t.Fatalf("RevokeInvitation = (%v, %v), want (%v, nil)", revokedAt, err, now)
	}

	repo.revokeRow.RevokedAt = &now
	_, err = svc.RevokeInvitation(ctx, 1, 10, 7)
	assertInvitationRefusal(t, err, 410, apiv3.CodeInvitationRevoked)
}

func TestCreateAndDeleteTeam(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	repo := &stubUIOrgAdminRepo{
		rights:       ports.UIOrgRights{OrgExists: true, Role: "member"},
		createTeamID: 42,
		teamSummary:  ports.UITeamSummary{ID: 42, OrganizationID: 10, Name: "Core"},
	}
	svc := NewUIService(repo, clk, "test")

	_, err := svc.CreateTeam(ctx, 1, 10, "Core")
	assertInvitationRefusal(t, err, 403, apiv3.CodeNotOrganizationAdmin)

	repo.rights.Role = "owner"
	repo.createTeamErr = ports.ErrTeamNameTaken
	_, err = svc.CreateTeam(ctx, 1, 10, "Core")
	assertInvitationRefusal(t, err, 409, apiv3.CodeNameTaken)

	repo.createTeamErr = nil
	teamRes, err := svc.CreateTeam(ctx, 1, 10, "  Core  ")
	if err != nil || teamRes.ID != 42 || teamRes.Name != "Core" {
		t.Fatalf("CreateTeam = (%+v, %v)", teamRes, err)
	}

	repo.teamSummaryErr = domain.ErrNotFound
	_, err = svc.DeleteTeam(ctx, 1, 42)
	assertInvitationRefusal(t, err, 404, apiv3.CodeUnknownTeam)

	repo.teamSummaryErr = nil
	repo.deleteTeamResult = ports.DeleteTeamTxResult{ThreadCount: 3}
	_, err = svc.DeleteTeam(ctx, 1, 42)
	assertInvitationRefusal(t, err, 409, apiv3.CodeTeamNotEmpty)

	repo.deleteTeamResult = ports.DeleteTeamTxResult{}
	delRes, err := svc.DeleteTeam(ctx, 1, 42)
	if err != nil || delRes.ID != 42 || delRes.Name != "Core" {
		t.Fatalf("DeleteTeam = (%+v, %v)", delRes, err)
	}
}
