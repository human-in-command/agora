package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// UIRemoveTeamMemberResult holds the resolved login and withdrawn thread IDs after removing a team member.
type UIRemoveTeamMemberResult struct {
	Login       string
	ThreadsLeft []int64
}

// UIOrgDepartureResult holds the departing member's login and withdrawn thread IDs.
type UIOrgDepartureResult struct {
	Login       string
	ThreadsLeft []int64
}

// AddTeamMember adds an organization member to a team after verifying manager rights.
func (s *UIService) AddTeamMember(ctx context.Context, actorUserID, teamID int64, rawLogin string) (string, error) {
	team, err := s.requireTeamOrgManager(ctx, actorUserID, teamID)
	if err != nil {
		return "", err
	}
	member, err := s.resolveOrgMember(ctx, team.OrganizationID, rawLogin)
	if err != nil {
		return "", err
	}
	now := s.clock.Now().UTC()
	if err := s.repo.AddTeamMemberTx(ctx, actorUserID, teamID, member.UserID, member.Login, now); err != nil {
		return "", err
	}
	return member.Login, nil
}

// RemoveTeamMember removes a member from a team, revoking team-scoped availabilities and participations.
func (s *UIService) RemoveTeamMember(ctx context.Context, actorUserID, teamID int64, rawLogin string) (UIRemoveTeamMemberResult, error) {
	team, err := s.requireTeamOrgManager(ctx, actorUserID, teamID)
	if err != nil {
		return UIRemoveTeamMemberResult{}, err
	}
	member, err := s.resolveOrgMember(ctx, team.OrganizationID, rawLogin)
	if err != nil {
		return UIRemoveTeamMemberResult{}, err
	}
	now := s.clock.Now().UTC()
	threadsLeft, err := s.repo.RemoveTeamMemberTx(ctx, ports.RemoveTeamMemberTxParams{
		ActorUserID:  actorUserID,
		TeamID:       teamID,
		TargetUserID: member.UserID,
		TargetLogin:  member.Login,
		Now:          now,
	})
	if err != nil {
		return UIRemoveTeamMemberResult{}, err
	}
	return UIRemoveTeamMemberResult{
		Login:       member.Login,
		ThreadsLeft: threadsLeft,
	}, nil
}

// LeaveOrganization removes the calling user from an organization.
func (s *UIService) LeaveOrganization(ctx context.Context, actorUserID, orgID int64) (UIOrgDepartureResult, error) {
	return s.orgDeparture(ctx, actorUserID, orgID, "")
}

// RemoveOrgMember removes a target member from an organization on behalf of an organization manager.
func (s *UIService) RemoveOrgMember(ctx context.Context, actorUserID, orgID int64, rawLogin string) (UIOrgDepartureResult, error) {
	return s.orgDeparture(ctx, actorUserID, orgID, strings.TrimSpace(rawLogin))
}

func (s *UIService) orgDeparture(ctx context.Context, actorUserID, orgID int64, targetLoginParam string) (UIOrgDepartureResult, error) {
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, orgID)
	if err != nil {
		return UIOrgDepartureResult{}, err
	}
	if !rights.OrgExists || rights.Role == "" {
		return UIOrgDepartureResult{}, errUnknownOrg()
	}

	targetID, targetLogin, targetRole, err := s.resolveDepartureTarget(ctx, actorUserID, orgID, rights.Role, targetLoginParam)
	if err != nil {
		return UIOrgDepartureResult{}, err
	}
	if targetID != actorUserID {
		if !orgRightsIsManager(rights) {
			return UIOrgDepartureResult{}, errNotOrgManager()
		}
		if targetRole == "owner" && rights.Role != "owner" {
			return UIOrgDepartureResult{}, errOrgRoleTooHigh()
		}
	}

	now := s.clock.Now().UTC()
	threadsLeft, err := s.repo.OrgDepartureTx(ctx, ports.OrgDepartureTxParams{
		ActorUserID:  actorUserID,
		OrgID:        orgID,
		TargetUserID: targetID,
		TargetLogin:  targetLogin,
		TargetRole:   targetRole,
		Now:          now,
	})
	if err != nil {
		if errors.Is(err, ports.ErrLastOrgOwner) {
			return UIOrgDepartureResult{}, domain.Conflict(
				apiv3.CodeLastOwner,
				"This is the last owner of the organization.",
				"Invite another owner first.",
			)
		}
		return UIOrgDepartureResult{}, err
	}
	return UIOrgDepartureResult{
		Login:       targetLogin,
		ThreadsLeft: threadsLeft,
	}, nil
}

// SetOrgAccountState enables or suspends an organization-scoped user account.
func (s *UIService) SetOrgAccountState(ctx context.Context, actorUserID, orgID int64, rawLogin, targetState string) (string, error) {
	loginParam := strings.ToLower(strings.TrimSpace(rawLogin))
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, orgID)
	if err != nil {
		return "", err
	}
	if !rights.OrgExists || rights.Role == "" {
		return "", errUnknownOrg()
	}
	if !orgRightsIsManager(rights) {
		return "", errNotOrgManager()
	}

	target, err := s.loadValidatedAccountStateTarget(ctx, actorUserID, orgID, rights.Role, loginParam)
	if err != nil {
		return "", err
	}

	now := s.clock.Now().UTC()
	err = s.repo.SetOrgAccountStateTx(ctx, ports.SetOrgAccountStateTxParams{
		ActorUserID:  actorUserID,
		OrgID:        orgID,
		TargetUserID: target.UserID,
		TargetLogin:  target.Login,
		TargetRole:   target.Role,
		TargetState:  targetState,
		Now:          now,
	})
	if err != nil {
		if errors.Is(err, ports.ErrLastActiveOrgAdmin) {
			return "", domain.Conflict(
				apiv3.CodeLastAdmin,
				"This is the last active admin of the organization.",
				"Appoint another admin first.",
			)
		}
		return "", err
	}
	return target.Login, nil
}

func (s *UIService) requireTeamOrgManager(ctx context.Context, actorUserID, teamID int64) (ports.UITeamSummary, error) {
	team, err := s.repo.GetTeamSummary(ctx, teamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.UITeamSummary{}, errUnknownOrg()
		}
		return ports.UITeamSummary{}, err
	}
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, team.OrganizationID)
	if err != nil {
		return ports.UITeamSummary{}, err
	}
	if !orgRightsSeesOrg(rights) {
		return ports.UITeamSummary{}, errUnknownOrg()
	}
	if !orgRightsIsManager(rights) {
		return ports.UITeamSummary{}, errNotOrgManager()
	}
	return team, nil
}

func (s *UIService) resolveOrgMember(ctx context.Context, orgID int64, rawLogin string) (ports.UIOrgMemberRow, error) {
	normLogin := strings.ToLower(strings.TrimSpace(rawLogin))
	member, err := s.repo.GetOrgMemberByLogin(ctx, orgID, normLogin)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.UIOrgMemberRow{}, domain.NotFound(
				apiv3.CodeNotMember,
				fmt.Sprintf("%q is not a member of the organization.", rawLogin),
				"Invite them first.",
			)
		}
		return ports.UIOrgMemberRow{}, err
	}
	return member, nil
}

func (s *UIService) resolveDepartureTarget(
	ctx context.Context,
	actorUserID, orgID int64,
	actorRole, targetLoginParam string,
) (int64, string, string, error) {
	if targetLoginParam == "" {
		login, err := s.repo.GetUserLoginByID(ctx, actorUserID)
		if err != nil {
			return 0, "", "", err
		}
		return actorUserID, login, actorRole, nil
	}
	member, err := s.resolveOrgMember(ctx, orgID, targetLoginParam)
	if err != nil {
		return 0, "", "", err
	}
	return member.UserID, member.Login, member.Role, nil
}

func (s *UIService) loadValidatedAccountStateTarget(
	ctx context.Context,
	actorUserID, orgID int64,
	actorRole, loginParam string,
) (ports.UIOrgAccountStateRow, error) {
	target, err := s.repo.GetOrgAccountStateTarget(ctx, orgID, loginParam)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.UIOrgAccountStateRow{}, errUnknownOrgAccount(loginParam)
		}
		return ports.UIOrgAccountStateRow{}, err
	}
	if target.Role == nil && !target.InvitedHere {
		return ports.UIOrgAccountStateRow{}, errUnknownOrgAccount(target.Login)
	}
	if target.UserID == actorUserID {
		return ports.UIOrgAccountStateRow{}, domain.Conflict(
			apiv3.RefusalCode("self"),
			"You cannot disable your own account.",
			"Ask another organization admin.",
		)
	}
	if target.PlatformAdmin {
		return ports.UIOrgAccountStateRow{}, domain.Forbidden(
			apiv3.RefusalCode("platform_admin"),
			"This is the platform admin account.",
			"This account cannot be modified from an organization.",
		)
	}
	if target.Role != nil && *target.Role == "owner" && actorRole != "owner" {
		return ports.UIOrgAccountStateRow{}, errOrgRoleTooHigh()
	}
	if target.OtherOrgsCount > 0 {
		return ports.UIOrgAccountStateRow{}, domain.Conflict(
			apiv3.CodeOtherOrganization,
			fmt.Sprintf("%q belongs to another organization.", target.Login),
			"Remove them from this organization instead.",
		)
	}
	return target, nil
}

func errOrgRoleTooHigh() error {
	return domain.Forbidden(
		apiv3.CodeRoleTooHigh,
		"An admin cannot grant or remove the owner role.",
		"Ask an owner of the organization.",
	)
}

func errUnknownOrgAccount(login string) error {
	return domain.NotFound(
		apiv3.CodeUnknownAccount,
		fmt.Sprintf("%q is not an account of this organization.", login),
		"Reload the People screen.",
	)
}
