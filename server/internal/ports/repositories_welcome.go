package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// WelcomeSessionExtras holds additional session, machine, and liaison metadata
// needed to build the full welcome sheet without modifying SessionDetail.
type WelcomeSessionExtras struct {
	RelaunchOf          *int64
	RelaunchOfCode      *string
	RelaunchOfRole      *string
	PushPausedAt        *time.Time
	Shell               *string
	SessionCapabilities []byte
	InstallationID      *int64
	RepositoryID        *int64
	InboxMsgCursor      int64
	InboxBCCursor       int64
	Deliverer           *string
	DelivererAt         *time.Time
	MachineSystem       []byte
	IsLiaison           bool
}

// WelcomeLaunchAction represents the spawn/handoff action attached to a session.
type WelcomeLaunchAction struct {
	ActionID        int64
	RequesterHandle string
	OriginThreadID  *int64
	OriginSubject   string
	IsParticipant   bool
	Parameters      []byte
}

// WelcomeOpenThreadRow represents a single open thread row for the welcome sheet.
type WelcomeOpenThreadRow struct {
	ID             int64
	Subject        string
	Type           string
	LastActivityAt time.Time
	Goal           *string
	GoalAt         *time.Time
	MessagesSince  int
	Unreceived     int
	MandateHolder  *int64
	MandateSession *int64
	MandateMode    string
	HolderName     string
	HolderMachine  string
	HolderOwnerID  int64
}

// WelcomeRepository defines the persistence operations required to build a
// full welcome sheet. It is implemented by *postgres.SessionRepo and
// type-asserted from SessionRepository inside app/welcome_service.go so
// ports/repositories.go remains untouched.
type WelcomeRepository interface {
	GetWelcomeSessionExtras(ctx context.Context, sessionID int64) (WelcomeSessionExtras, error)
	GetInstallationCapabilities(ctx context.Context, machineID int64, tool string) ([]byte, error)
	GetAttachedLaunchAction(ctx context.Context, sessionID, agentID int64) (*WelcomeLaunchAction, error)
	ListAcceptedInvitations(ctx context.Context, sessionID int64) ([]domain.WelcomeInvitation, error)
	ListWelcomeOpenThreads(ctx context.Context, agentID, sessionID int64, limit int, briefExclude map[int64]int64) ([]WelcomeOpenThreadRow, error)
	ListAndMarkWelcomeRequests(ctx context.Context, agentID, sessionID int64, limit int, effectiveMode string, now time.Time) ([]domain.WelcomeRequestItem, int, error)
	ListAndMarkWelcomeBreadcrumbs(ctx context.Context, agentID, sessionID int64, limit int, effectiveMode string, now time.Time) ([]domain.WelcomeBreadcrumbItem, int, error)
	CountInboxPending(ctx context.Context, agentID, sessionID int64, startedAt time.Time) (int, error)
	GetOwnerHuman(ctx context.Context, ownerUserID int64) (domain.WelcomeAskHuman, error)
	GetWelcomeRepositoryInput(ctx context.Context, ownerUserID, machineID int64, repositoryID *int64, repoName, cwd string) (*domain.WelcomeRepoInput, error)
	ListSharedExternalThreads(ctx context.Context, agentID, sessionID, ownerUserID int64, now time.Time) ([]int64, error)
}
