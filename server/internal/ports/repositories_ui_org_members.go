package ports

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrLastOrgOwner is returned when removing or leaving would leave an organization without an owner.
	ErrLastOrgOwner = errors.New("last organization owner")
	// ErrLastActiveOrgAdmin is returned when suspending the last active owner/admin of an organization.
	ErrLastActiveOrgAdmin = errors.New("last active organization admin")
)

// UIOrgMemberRow holds the resolved identity and role of an organization member.
type UIOrgMemberRow struct {
	UserID int64
	Login  string
	Role   string
}

// UIOrgAccountStateRow holds the target user's organization-scoped account state metadata.
type UIOrgAccountStateRow struct {
	UserID         int64
	Login          string
	PlatformAdmin  bool
	Role           *string
	InvitedHere    bool
	OtherOrgsCount int
}

// RemoveTeamMemberTxParams carries inputs for removing a member from a team.
type RemoveTeamMemberTxParams struct {
	ActorUserID  int64
	TeamID       int64
	TargetUserID int64
	TargetLogin  string
	Now          time.Time
}

// OrgDepartureTxParams carries inputs for a member leaving or being removed from an organization.
type OrgDepartureTxParams struct {
	ActorUserID  int64
	OrgID        int64
	TargetUserID int64
	TargetLogin  string
	TargetRole   string
	Now          time.Time
}

// SetOrgAccountStateTxParams carries inputs for enabling or suspending an organization account.
type SetOrgAccountStateTxParams struct {
	ActorUserID  int64
	OrgID        int64
	TargetUserID int64
	TargetLogin  string
	TargetRole   *string
	TargetState  string
	Now          time.Time
}

// UIOrgMembersRepository handles team membership, organization departure, and account state persistence.
type UIOrgMembersRepository interface {
	GetOrgMemberByLogin(ctx context.Context, orgID int64, normLogin string) (UIOrgMemberRow, error)
	GetUserLoginByID(ctx context.Context, userID int64) (string, error)
	AddTeamMemberTx(ctx context.Context, actorUserID, teamID, targetUserID int64, exactLogin string, now time.Time) error
	RemoveTeamMemberTx(ctx context.Context, p RemoveTeamMemberTxParams) ([]int64, error)
	OrgDepartureTx(ctx context.Context, p OrgDepartureTxParams) ([]int64, error)
	GetOrgAccountStateTarget(ctx context.Context, orgID int64, normLogin string) (UIOrgAccountStateRow, error)
	SetOrgAccountStateTx(ctx context.Context, p SetOrgAccountStateTxParams) error
}
