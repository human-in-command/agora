package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	orgDefaultTeamName = "Général"
	orgInvitationTTL   = 72 * time.Hour
)

// UICreateOrganizationResult holds the created organization and default team IDs.
type UICreateOrganizationResult struct {
	ID            int64
	Name          string
	DefaultTeamID int64
}

// UICreateInvitationInput carries the request fields for creating an organization invitation.
type UICreateInvitationInput struct {
	ActorUserID int64
	OrgID       int64
	Role        string
	TeamID      *int64
	Label       *string
	Email       *string
}

// UICreateInvitationResult holds the newly created invitation details and raw one-time code.
type UICreateInvitationResult struct {
	ID        int64
	Code      string
	Role      string
	TeamID    *int64
	Label     *string
	Email     *string
	ExpiresAt time.Time
}

// UICreateTeamResult holds the created team summary.
type UICreateTeamResult struct {
	ID             int64
	Name           string
	OrganizationID int64
}

// UIDeleteTeamResult holds the deleted team identity.
type UIDeleteTeamResult struct {
	ID   int64
	Name string
}

// GetOrgRights returns the user's rights and organization metadata for the given organization.
func (s *UIService) GetOrgRights(ctx context.Context, userID, orgID int64) (ports.UIOrgRights, error) {
	return s.repo.GetOrgRights(ctx, userID, orgID)
}

// CreateOrganization validates the name, checks platform admin rights, and creates an organization with a default team.
func (s *UIService) CreateOrganization(ctx context.Context, actorUserID int64, rawName string) (UICreateOrganizationResult, error) {
	name, err := validateInvitationShortName(rawName, "name")
	if err != nil {
		return UICreateOrganizationResult{}, err
	}
	isPlatformAdmin, err := s.repo.IsUserPlatformAdmin(ctx, actorUserID)
	if err != nil {
		return UICreateOrganizationResult{}, err
	}
	if !isPlatformAdmin {
		return UICreateOrganizationResult{}, domain.Forbidden(
			apiv3.CodeNotPlatformAdmin,
			"Only the platform admin can create an organization.",
			"Ask a platform administrator to create it.",
		)
	}
	now := s.clock.Now().UTC()
	res, err := s.repo.CreateOrganizationTx(ctx, ports.CreateOrganizationTxParams{
		ActorUserID:     actorUserID,
		Name:            name,
		DefaultTeamName: orgDefaultTeamName,
		Now:             now,
	})
	if err != nil {
		if errors.Is(err, ports.ErrOrgNameTaken) {
			return UICreateOrganizationResult{}, domain.Conflict(
				apiv3.CodeNameTaken,
				fmt.Sprintf("An organization is already named %q.", name),
				"Choose another name.",
			)
		}
		return UICreateOrganizationResult{}, err
	}
	return UICreateOrganizationResult{
		ID:            res.OrgID,
		Name:          name,
		DefaultTeamID: res.DefaultTeamID,
	}, nil
}

// RenameOrganization validates the name, checks manager rights, and renames an organization.
func (s *UIService) RenameOrganization(ctx context.Context, actorUserID, orgID int64, rawName string) (string, error) {
	name, err := validateInvitationShortName(rawName, "name")
	if err != nil {
		return "", err
	}
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, orgID)
	if err != nil {
		return "", err
	}
	if !orgRightsSeesOrg(rights) {
		return "", errUnknownOrg()
	}
	if !orgRightsIsManager(rights) {
		return "", errNotOrgManager()
	}
	err = s.repo.RenameOrganizationTx(ctx, ports.RenameOrganizationTxParams{
		ActorUserID: actorUserID,
		OrgID:       orgID,
		OldName:     rights.OrgName,
		NewName:     name,
		Now:         s.clock.Now().UTC(),
	})
	if err != nil {
		if errors.Is(err, ports.ErrOrgNameTaken) {
			return "", domain.Conflict(
				apiv3.CodeNameTaken,
				fmt.Sprintf("An organization is already named %q.", name),
				"Choose another name.",
			)
		}
		return "", err
	}
	return name, nil
}

// CreateInvitation validates inputs, checks role-granting rights, generates a code, and creates an invitation.
func (s *UIService) CreateInvitation(ctx context.Context, in UICreateInvitationInput) (UICreateInvitationResult, error) {
	role, emailPtr, labelPtr, err := validateCreateInvitationFields(in)
	if err != nil {
		return UICreateInvitationResult{}, err
	}
	rights, err := s.repo.GetOrgRights(ctx, in.ActorUserID, in.OrgID)
	if err != nil {
		return UICreateInvitationResult{}, err
	}
	if err := checkCreateInvitationRights(rights, role); err != nil {
		return UICreateInvitationResult{}, err
	}
	if in.TeamID != nil {
		teamOK, err := s.repo.TeamBelongsToOrg(ctx, *in.TeamID, in.OrgID)
		if err != nil {
			return UICreateInvitationResult{}, err
		}
		if !teamOK {
			return UICreateInvitationResult{}, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"No team with this ID in the organization.",
				"Reload the People screen.",
			)
		}
	}

	code, err := generateOrgInvitationCode()
	if err != nil {
		return UICreateInvitationResult{}, err
	}
	normCode, _ := normalizeInvitationCode(code)
	codeHash := SHA256Hex(normCode)
	now := s.clock.Now().UTC()
	expiresAt := now.Add(orgInvitationTTL)

	invID, err := s.repo.CreateInvitationTx(ctx, ports.CreateInvitationTxParams{
		ActorUserID: in.ActorUserID,
		OrgID:       in.OrgID,
		TeamID:      in.TeamID,
		Role:        role,
		Label:       labelPtr,
		Email:       emailPtr,
		CodeHash:    codeHash,
		Now:         now,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return UICreateInvitationResult{}, err
	}
	return UICreateInvitationResult{
		ID:        invID,
		Code:      code,
		Role:      role,
		TeamID:    in.TeamID,
		Label:     labelPtr,
		Email:     emailPtr,
		ExpiresAt: expiresAt,
	}, nil
}

// RevokeInvitation checks rights and invitation usability, then revokes an active invitation.
func (s *UIService) RevokeInvitation(ctx context.Context, actorUserID, orgID, invID int64) (time.Time, error) {
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, orgID)
	if err != nil {
		return time.Time{}, err
	}
	if !orgRightsSeesOrg(rights) {
		return time.Time{}, errUnknownOrg()
	}

	now := s.clock.Now().UTC()
	err = s.repo.RevokeInvitationTx(ctx, orgID, invID, actorUserID, now, func(row ports.RevokeInvitationRow) error {
		if !canRevokeInvitation(rights, actorUserID, row.CreatedByUserID) {
			return errNotOrgManager()
		}
		return checkInvitationUsable(true, row.RevokedAt, row.UsedAt, row.ExpiresAt, now)
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return time.Time{}, checkInvitationUsable(false, nil, nil, time.Time{}, now)
		}
		return time.Time{}, err
	}
	return now, nil
}

// CreateTeam validates the team name, checks manager rights, and creates a team in the organization.
func (s *UIService) CreateTeam(ctx context.Context, actorUserID, orgID int64, rawName string) (UICreateTeamResult, error) {
	name, err := validateInvitationShortName(rawName, "name")
	if err != nil {
		return UICreateTeamResult{}, err
	}
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, orgID)
	if err != nil {
		return UICreateTeamResult{}, err
	}
	if !orgRightsSeesOrg(rights) {
		return UICreateTeamResult{}, errUnknownOrg()
	}
	if !orgRightsIsManager(rights) {
		return UICreateTeamResult{}, errNotOrgManager()
	}
	teamID, err := s.repo.CreateTeamTx(ctx, ports.CreateTeamTxParams{
		ActorUserID: actorUserID,
		OrgID:       orgID,
		Name:        name,
		Now:         s.clock.Now().UTC(),
	})
	if err != nil {
		if errors.Is(err, ports.ErrTeamNameTaken) {
			return UICreateTeamResult{}, domain.Conflict(
				apiv3.CodeNameTaken,
				fmt.Sprintf("A team is already named %q.", name),
				"Choose another name.",
			)
		}
		return UICreateTeamResult{}, err
	}
	return UICreateTeamResult{
		ID:             teamID,
		Name:           name,
		OrganizationID: orgID,
	}, nil
}

// DeleteTeam checks rights, verifies the team has no threads, and deletes it.
func (s *UIService) DeleteTeam(ctx context.Context, actorUserID, teamID int64) (UIDeleteTeamResult, error) {
	team, err := s.repo.GetTeamSummary(ctx, teamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UIDeleteTeamResult{}, errUnknownTeam()
		}
		return UIDeleteTeamResult{}, err
	}
	rights, err := s.repo.GetOrgRights(ctx, actorUserID, team.OrganizationID)
	if err != nil {
		return UIDeleteTeamResult{}, err
	}
	if !orgRightsSeesOrg(rights) {
		return UIDeleteTeamResult{}, errUnknownTeam()
	}
	if !orgRightsIsManager(rights) {
		return UIDeleteTeamResult{}, errNotOrgManager()
	}

	res, err := s.repo.DeleteTeamTx(ctx, teamID, team.OrganizationID, actorUserID, team.Name, s.clock.Now().UTC())
	if err != nil {
		return UIDeleteTeamResult{}, err
	}
	if res.NotFound {
		return UIDeleteTeamResult{}, errUnknownTeam()
	}
	if res.ThreadCount > 0 {
		return UIDeleteTeamResult{}, domain.Conflict(
			apiv3.CodeTeamNotEmpty,
			fmt.Sprintf("Team %q still has %d thread(s) and cannot be deleted.", team.Name, res.ThreadCount),
			"Remove or relocate all threads in this team before deleting it.",
		)
	}
	return UIDeleteTeamResult{ID: teamID, Name: team.Name}, nil
}

func validateCreateInvitationFields(in UICreateInvitationInput) (string, *string, *string, error) {
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = "member"
	}
	switch role {
	case "owner", "admin", "member", "guest":
	default:
		return "", nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unknown role %q.", role),
			"Choose one of: owner, admin, member, guest.",
			apiv3.FieldProblem{Name: "role", Problem: "invalid_value"},
		)
	}
	var emailPtr *string
	if in.Email != nil && strings.TrimSpace(*in.Email) != "" {
		email, err := normalizeAndValidateInvitationEmail(*in.Email)
		if err != nil {
			return "", nil, nil, err
		}
		emailPtr = &email
	}
	var labelPtr *string
	if in.Label != nil && strings.TrimSpace(*in.Label) != "" {
		lbl, err := validateInvitationShortName(*in.Label, "label")
		if err != nil {
			return "", nil, nil, err
		}
		labelPtr = &lbl
	}
	return role, emailPtr, labelPtr, nil
}

func checkCreateInvitationRights(rights ports.UIOrgRights, role string) error {
	if !orgRightsSeesOrg(rights) {
		return errUnknownOrg()
	}
	switch {
	case rights.Role == "owner" || (rights.Role == "" && rights.PlatformAdmin):
		return nil
	case rights.Role == "admin":
		if role == "owner" {
			return domain.Forbidden(
				apiv3.CodeRoleTooHigh,
				"An admin cannot grant or remove the owner role.",
				"Ask an owner of the organization.",
			)
		}
		return nil
	default:
		return errNotOrgManager()
	}
}

func generateOrgInvitationCode() (string, error) {
	max := big.NewInt(int64(len(invitationAlphabet)))
	raw := make([]byte, invitationCodeLen)
	for i := 0; i < invitationCodeLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generate invitation code: %w", err)
		}
		raw[i] = invitationAlphabet[n.Int64()]
	}
	return fmt.Sprintf("%s-%s-%s-%s", raw[0:4], raw[4:8], raw[8:12], raw[12:16]), nil
}

func orgRightsSeesOrg(r ports.UIOrgRights) bool {
	return r.OrgExists && (r.PlatformAdmin || r.Role != "")
}

func orgRightsIsManager(r ports.UIOrgRights) bool {
	return r.Role == "owner" || r.Role == "admin"
}

func canRevokeInvitation(r ports.UIOrgRights, actorUserID, createdByUserID int64) bool {
	return orgRightsIsManager(r) || (r.PlatformAdmin && createdByUserID == actorUserID)
}

func errUnknownOrg() error {
	return domain.NotFound(
		apiv3.CodeUnknownOrganization,
		"No organization with this ID.",
		"Reload the People screen.",
	)
}

func errNotOrgManager() error {
	return domain.Forbidden(
		apiv3.CodeNotOrganizationAdmin,
		"This action requires an organization admin.",
		"Ask an owner or admin of the organization.",
	)
}

func errUnknownTeam() error {
	return domain.NotFound(
		apiv3.CodeUnknownTeam,
		"No team with this ID.",
		"Reload the Teams screen.",
	)
}
