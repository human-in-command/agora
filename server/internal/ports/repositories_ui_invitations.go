package ports

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrAlreadyOrganizationMember is returned when an existing user already belongs to the invitation's organization.
	ErrAlreadyOrganizationMember = errors.New("already organization member")
	// ErrInvitationAlreadyUsed is returned when an invitation is concurrently marked used before update.
	ErrInvitationAlreadyUsed = errors.New("invitation already used")
)

// InvitationPreviewRow holds organization, role, and status fields for invitation preview.
type InvitationPreviewRow struct {
	OrganizationName  string
	OrganizationState string
	Role              string
	Email             *string
	ExpiresAt         time.Time
	UsedAt            *time.Time
	RevokedAt         *time.Time
}

// InvitationStatusRow holds the minimal status fields needed to pre-validate an invitation.
type InvitationStatusRow struct {
	OrganizationState string
	ExpiresAt         time.Time
	UsedAt            *time.Time
	RevokedAt         *time.Time
}

// LockedInvitationRow holds the locked invitation and organization metadata during acceptance.
type LockedInvitationRow struct {
	ID                int64
	OrganizationID    int64
	OrganizationName  string
	OrganizationState string
	TeamID            *int64
	Role              string
	Email             *string
	ExpiresAt         time.Time
	UsedAt            *time.Time
	RevokedAt         *time.Time
}

// ExistingUserIdentity represents a user's login, display name, and email for uniqueness checks.
type ExistingUserIdentity struct {
	Login       string
	DisplayName string
	Email       string
}

// ResolvedInvitationNewUser holds the validated new user attributes computed by the application service.
type ResolvedInvitationNewUser struct {
	Login          string
	DisplayName    string
	Email          string
	CodeFactorHash []byte
}

// InvitationSessionParams holds the UI session metadata created when a new user accepts an invitation.
type InvitationSessionParams struct {
	TokenHash string
	ExpiresAt time.Time
	ClientIP  string
	Origin    string
	Browser   string
}

// AcceptInvitationTxParams configures an invitation acceptance transaction.
type AcceptInvitationTxParams struct {
	CodeHash      string
	Now           time.Time
	AsCurrentUser bool
	CurrentUserID int64
	Session       *InvitationSessionParams
}

// AcceptInvitationTxResult holds the committed user and organization outcome of invitation acceptance.
type AcceptInvitationTxResult struct {
	UserID           int64
	Login            string
	DisplayName      string
	Email            string
	NewUser          bool
	OrganizationID   int64
	OrganizationName string
	Role             string
}

// UIInvitationsRepository defines persistence operations for UI invitation preview and acceptance.
type UIInvitationsRepository interface {
	GetInvitationPreviewByHash(ctx context.Context, codeHash string) (InvitationPreviewRow, error)
	ListUserDisplayNames(ctx context.Context) ([]string, error)
	GetInvitationStatusByHash(ctx context.Context, codeHash string) (InvitationStatusRow, error)
	AcceptInvitationTx(
		ctx context.Context,
		p AcceptInvitationTxParams,
		checkUsable func(inv LockedInvitationRow) error,
		resolveNewUser func(inv LockedInvitationRow, checkEmailTaken func(string) (bool, error), loadExisting func() ([]ExistingUserIdentity, error)) (ResolvedInvitationNewUser, error),
	) (AcceptInvitationTxResult, error)
}
