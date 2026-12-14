package app

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type stubUIOrgMembersRepo struct {
	ports.UIRepository
	rights            ports.UIOrgRights
	teamSummary       ports.UITeamSummary
	teamSummaryErr    error
	memberRow         ports.UIOrgMemberRow
	memberErr         error
	userLogin         string
	removeThreadsLeft []int64
	departureThreads  []int64
	departureErr      error
	accountTarget     ports.UIOrgAccountStateRow
	accountTargetErr  error
	setStateErr       error
	lastAddTeamID     int64
	lastRemoveParams  ports.RemoveTeamMemberTxParams
	lastDeparture     ports.OrgDepartureTxParams
	lastAccountState  ports.SetOrgAccountStateTxParams
}

var _ ports.UIOrgMembersRepository = (*stubUIOrgMembersRepo)(nil)

func (s *stubUIOrgMembersRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return s.rights, nil
}
func (s *stubUIOrgMembersRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return s.teamSummary, s.teamSummaryErr
}
func (s *stubUIOrgMembersRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return s.memberRow, s.memberErr
}
func (s *stubUIOrgMembersRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return s.userLogin, nil
}
func (s *stubUIOrgMembersRepo) AddTeamMemberTx(_ context.Context, _, teamID, _ int64, _ string, _ time.Time) error {
	s.lastAddTeamID = teamID
	return nil
}
func (s *stubUIOrgMembersRepo) RemoveTeamMemberTx(_ context.Context, p ports.RemoveTeamMemberTxParams) ([]int64, error) {
	s.lastRemoveParams = p
	return s.removeThreadsLeft, nil
}
func (s *stubUIOrgMembersRepo) OrgDepartureTx(_ context.Context, p ports.OrgDepartureTxParams) ([]int64, error) {
	s.lastDeparture = p
	return s.departureThreads, s.departureErr
}
func (s *stubUIOrgMembersRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return s.accountTarget, s.accountTargetErr
}
func (s *stubUIOrgMembersRepo) SetOrgAccountStateTx(_ context.Context, p ports.SetOrgAccountStateTxParams) error {
	s.lastAccountState = p
	return s.setStateErr
}

func TestAddAndRemoveTeamMember(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	repo := &stubUIOrgMembersRepo{
		rights:            ports.UIOrgRights{OrgExists: true, Role: "admin"},
		teamSummary:       ports.UITeamSummary{ID: 10, OrganizationID: 1, Name: "Core"},
		memberRow:         ports.UIOrgMemberRow{UserID: 42, Login: "alice", Role: "member"},
		removeThreadsLeft: []int64{2, 9},
	}
	svc := NewUIService(repo, clk, "test")

	repo.teamSummaryErr = domain.ErrNotFound
	_, err := svc.AddTeamMember(ctx, 1, 10, "alice")
	assertInvitationRefusal(t, err, 404, apiv3.CodeUnknownOrganization)

	repo.teamSummaryErr = nil
	repo.rights = ports.UIOrgRights{OrgExists: true, Role: "member"}
	_, err = svc.AddTeamMember(ctx, 1, 10, "alice")
	assertInvitationRefusal(t, err, 403, apiv3.CodeNotOrganizationAdmin)

	repo.rights = ports.UIOrgRights{OrgExists: true, Role: "admin"}
	repo.memberErr = domain.ErrNotFound
	_, err = svc.AddTeamMember(ctx, 1, 10, "alice")
	assertInvitationRefusal(t, err, 404, apiv3.CodeNotMember)

	repo.memberErr = nil
	login, err := svc.AddTeamMember(ctx, 1, 10, " Alice ")
	if err != nil || login != "alice" || repo.lastAddTeamID != 10 {
		t.Fatalf("unexpected AddTeamMember result: login=%q team=%d err=%v", login, repo.lastAddTeamID, err)
	}

	res, err := svc.RemoveTeamMember(ctx, 1, 10, "alice")
	if err != nil || res.Login != "alice" || len(res.ThreadsLeft) != 2 {
		t.Fatalf("unexpected RemoveTeamMember result: %+v err=%v", res, err)
	}
}

func TestLeaveAndRemoveOrgMember(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	repo := &stubUIOrgMembersRepo{
		rights:           ports.UIOrgRights{OrgExists: true, Role: "owner"},
		userLogin:        "owner1",
		departureThreads: []int64{4},
		departureErr:     ports.ErrLastOrgOwner,
	}
	svc := NewUIService(repo, clk, "test")

	_, err := svc.LeaveOrganization(ctx, 1, 10)
	assertInvitationRefusal(t, err, 409, apiv3.CodeLastOwner)

	repo.departureErr = nil
	res, err := svc.LeaveOrganization(ctx, 1, 10)
	if err != nil || res.Login != "owner1" || len(res.ThreadsLeft) != 1 {
		t.Fatalf("unexpected LeaveOrganization result: %+v err=%v", res, err)
	}

	repo.rights = ports.UIOrgRights{OrgExists: true, Role: "admin"}
	repo.memberRow = ports.UIOrgMemberRow{UserID: 42, Login: "owner2", Role: "owner"}
	_, err = svc.RemoveOrgMember(ctx, 1, 10, "owner2")
	assertInvitationRefusal(t, err, 403, apiv3.CodeRoleTooHigh)

	repo.memberRow = ports.UIOrgMemberRow{UserID: 42, Login: "bob", Role: "member"}
	res, err = svc.RemoveOrgMember(ctx, 1, 10, "bob")
	if err != nil || res.Login != "bob" || repo.lastDeparture.TargetUserID != 42 {
		t.Fatalf("unexpected RemoveOrgMember result: %+v err=%v", res, err)
	}
}

func TestSetOrgAccountState(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	ownerRole := "owner"
	adminRole := "admin"
	repo := &stubUIOrgMembersRepo{
		rights: ports.UIOrgRights{OrgExists: true, Role: "admin"},
	}
	svc := NewUIService(repo, clk, "test")

	repo.accountTarget = ports.UIOrgAccountStateRow{UserID: 1, Login: "self", Role: &adminRole}
	_, err := svc.SetOrgAccountState(ctx, 1, 10, "self", "suspended")
	assertInvitationRefusal(t, err, 409, apiv3.RefusalCode("self"))

	repo.accountTarget = ports.UIOrgAccountStateRow{UserID: 2, Login: "root", PlatformAdmin: true, Role: &adminRole}
	_, err = svc.SetOrgAccountState(ctx, 1, 10, "root", "suspended")
	assertInvitationRefusal(t, err, 403, apiv3.RefusalCode("platform_admin"))

	repo.accountTarget = ports.UIOrgAccountStateRow{UserID: 2, Login: "boss", Role: &ownerRole}
	_, err = svc.SetOrgAccountState(ctx, 1, 10, "boss", "suspended")
	assertInvitationRefusal(t, err, 403, apiv3.CodeRoleTooHigh)

	repo.rights = ports.UIOrgRights{OrgExists: true, Role: "owner"}
	repo.accountTarget = ports.UIOrgAccountStateRow{UserID: 2, Login: "multi", Role: &adminRole, OtherOrgsCount: 1}
	_, err = svc.SetOrgAccountState(ctx, 1, 10, "multi", "suspended")
	assertInvitationRefusal(t, err, 409, apiv3.CodeOtherOrganization)

	repo.accountTarget = ports.UIOrgAccountStateRow{UserID: 2, Login: "onlyadmin", Role: &adminRole}
	repo.setStateErr = ports.ErrLastActiveOrgAdmin
	_, err = svc.SetOrgAccountState(ctx, 1, 10, "onlyadmin", "suspended")
	assertInvitationRefusal(t, err, 409, apiv3.CodeLastAdmin)

	repo.setStateErr = nil
	login, err := svc.SetOrgAccountState(ctx, 1, 10, "onlyadmin", "active")
	if err != nil || login != "onlyadmin" || repo.lastAccountState.TargetState != "active" {
		t.Fatalf("unexpected SetOrgAccountState result: login=%q state=%q err=%v", login, repo.lastAccountState.TargetState, err)
	}
}
