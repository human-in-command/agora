package ports

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrOrgNameTaken is returned when creating or renaming an organization to an already used name.
	ErrOrgNameTaken = errors.New("organization name already taken")
	// ErrTeamNameTaken is returned when creating a team with a name already used in the organization.
	ErrTeamNameTaken = errors.New("team name already taken")
	// ErrTeamNotEmpty is returned when deleting a team that still owns threads.
	ErrTeamNotEmpty = errors.New("team not empty")
)

// UIOrgRights holds a user's role and visibility state for an organization.
type UIOrgRights struct {
	PlatformAdmin bool
	Role          string
	OrgExists     bool
	OrgName       string
	OrgState      string
}

// CreateOrganizationTxParams carries inputs for creating an organization and its default team.
type CreateOrganizationTxParams struct {
	ActorUserID     int64
	Name            string
	DefaultTeamName string
	Now             time.Time
}

// CreateOrganizationTxResult returns the created organization and default team IDs.
type CreateOrganizationTxResult struct {
	OrgID         int64
	DefaultTeamID int64
}

// RenameOrganizationTxParams carries inputs for renaming an organization.
type RenameOrganizationTxParams struct {
	ActorUserID int64
	OrgID       int64
	OldName     string
	NewName     string
	Now         time.Time
}

// CreateInvitationTxParams carries inputs for inserting an organization invitation.
type CreateInvitationTxParams struct {
	ActorUserID int64
	OrgID       int64
	TeamID      *int64
	Role        string
	Label       *string
	Email       *string
	CodeHash    string
	Now         time.Time
	ExpiresAt   time.Time
}

// RevokeInvitationRow holds the invitation fields checked before revoking.
type RevokeInvitationRow struct {
	CreatedByUserID int64
	ExpiresAt       time.Time
	UsedAt          *time.Time
	RevokedAt       *time.Time
}

// CreateTeamTxParams carries inputs for creating a team in an organization.
type CreateTeamTxParams struct {
	ActorUserID int64
	OrgID       int64
	Name        string
	Now         time.Time
}

// UITeamSummary holds the minimal team fields needed before deletion.
type UITeamSummary struct {
	ID             int64
	OrganizationID int64
	Name           string
}

// DeleteTeamTxResult reports the outcome of a team deletion transaction.
type DeleteTeamTxResult struct {
	NotFound    bool
	ThreadCount int64
}

// UIOrgAdminRepository provides persistence for UI organization, team, and invitation administration.
type UIOrgAdminRepository interface {
	GetOrgRights(ctx context.Context, userID, orgID int64) (UIOrgRights, error)
	IsUserPlatformAdmin(ctx context.Context, userID int64) (bool, error)
	CreateOrganizationTx(ctx context.Context, p CreateOrganizationTxParams) (CreateOrganizationTxResult, error)
	RenameOrganizationTx(ctx context.Context, p RenameOrganizationTxParams) error
	TeamBelongsToOrg(ctx context.Context, teamID, orgID int64) (bool, error)
	CreateInvitationTx(ctx context.Context, p CreateInvitationTxParams) (int64, error)
	RevokeInvitationTx(ctx context.Context, orgID, invID, actorUserID int64, now time.Time, checkAllowed func(RevokeInvitationRow) error) error
	CreateTeamTx(ctx context.Context, p CreateTeamTxParams) (int64, error)
	GetTeamSummary(ctx context.Context, teamID int64) (UITeamSummary, error)
	DeleteTeamTx(ctx context.Context, teamID, orgID, actorUserID int64, teamName string, now time.Time) (DeleteTeamTxResult, error)
}
