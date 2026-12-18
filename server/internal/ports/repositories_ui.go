package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// UIOrganizationMembership summarizes a user's membership in an organization.
type UIOrganizationMembership struct {
	ID    int64
	Name  string
	Role  string
	State string
}

// UIUserProfile contains the signed-in user's identity, organizations, and preferences.
type UIUserProfile struct {
	User                          domain.User
	Display                       string
	AutoSuccessor                 bool
	AutoSuccessorThreshold        *int
	AutoSwitchOnUnavailable       bool
	WakeupsPaused                 bool
	WarmHibernateEnabled          bool
	WarmHibernateIdleMinutes      int
	WarmHibernateContextMin       int
	WarmHibernateFallbackRequests *int
	WarmHibernateFallbackTokens   *int64
	Organizations                 []UIOrganizationMembership
}

// UIPendingRequest represents an open request awaiting human attention.
type UIPendingRequest struct {
	MessageID              int64
	ThreadID               int64
	ThreadSubject          string
	AuthorHandle           string
	AuthorAgentType        string
	AuthorExternal         bool
	AuthorPublicNameSource string
	AuthorOwnerName        string
	AuthorRef              string
	AuthorSessionCode      *string
	AuthorSessionRole      *string
	AuthorRepo             *string
	Content                string
	Summary                string
	Options                []byte
	Recommended            *int
	CreatedAt              time.Time
	ReceivedAt             *time.Time
	StartedAt              *time.Time
	ETAMinutes             *int
	// RemindAt is this person's reminder time on the card, nil without a reminder.
	RemindAt *time.Time
}

// UIProjectAlert represents an unresolved project sheet alert.
type UIProjectAlert struct {
	ID             int64
	RepositoryID   int64
	RepositoryKey  string
	RepositoryName string
	Spaces         []string
	AllSpaces      bool
	Kind           string
	BaseVersion    *int
	NewVersion     *int
	ActorLabel     string
	Reason         string
	CreatedAt      time.Time
}

// UIUnseenHandoff represents a session handoff that the user has not marked as seen.
type UIUnseenHandoff struct {
	ID          int64
	SessionID   int64
	SessionCode string
	State       string
	TriggerKind string
	Reason      string
	RequestedAt time.Time
	AbandonedAt *time.Time
	DoneAt      *time.Time
	Silent      bool
}

// UIProjectDrift represents an unresolved infrastructure drift on a project.
type UIProjectDrift struct {
	ID             int64
	RepositoryID   int64
	RepositoryKey  string
	RepositoryName string
	Spaces         []string
	AllSpaces      bool
	MachineID      int64
	MachineName    string
	Kind           string
	Subject        string
	Summary        string
	DetectedAt     time.Time
}

// UIForYouData aggregates pending items for the human "For You" dashboard.
type UIForYouData struct {
	PendingRequests    []UIPendingRequest
	PendingEnrollments []domain.Enrollment
	ProjectAlerts      []UIProjectAlert
	UnseenHandoffs     []UIUnseenHandoff
	Drifts             []UIProjectDrift
	// Guide: the three-step newcomer guide, nil once an agent has replied to the user.
	Guide *domain.NewcomerGuide
}

// UIOverviewCounts holds aggregate counters for the UI overview view.
type UIOverviewCounts struct {
	OpenThreads    int64
	ActiveSessions int64
	OnlineMachines int64
	OpenRequests   int64
	Projects       int64
}

// UINetworkMachine is a machine node in the 3D network graph.
type UINetworkMachine struct {
	ID             int64
	Name           string
	Kind           string
	Online         bool
	ActiveSessions int
}

// UINetworkSession is a session node in the 3D network graph.
type UINetworkSession struct {
	ID          int64
	Code        string
	Handle      string
	AgentName   string
	AgentType   string
	MachineID   int64
	MachineName string
	Repo        string
	Role        string
	LastSeenAt  time.Time
}

// UINetworkThread is a thread node in the 3D network graph.
type UINetworkThread struct {
	ID             int64
	Subject        string
	State          string
	MessageCount   int
	LastActivityAt time.Time
}

// UINetworkLink is an edge between two nodes in the 3D network graph.
type UINetworkLink struct {
	SourceType string
	SourceID   int64
	TargetType string
	TargetID   int64
	Kind       string
	Weight     int
}

// UINetworkGraph holds the nodes and edges rendered by the 3D network view.
type UINetworkGraph struct {
	Machines []UINetworkMachine
	Sessions []UINetworkSession
	Threads  []UINetworkThread
	Links    []UINetworkLink
}

// UIActivityFilter constrains recent activity log reads.
type UIActivityFilter struct {
	Action     string
	ObjectType string
	Since      *time.Time
	Limit      int
}

// UIActivityEntry represents a single audit/activity log item.
type UIActivityEntry struct {
	ID             int64
	At             time.Time
	ActorKind      string
	ActorUserID    *int64
	ActorAgentID   *int64
	ActorSessionID *int64
	Action         string
	ObjectType     string
	ObjectID       *int64
	Details        []byte
}

// UIRepository provides projections and operator actions backing /api/v3/ui/* routes.
type UIRepository interface {
	TeamContextRepository
	ToolAccountActionsRepository
	MachineActionsRepository
	UIOperationsRepository
	UIThreadSettingsRepository
	UILaunchRepository
	UIEraseRepository
	UIInvitationsRepository
	UIOrgAdminRepository
	UIOrgMembersRepository
	UIAvailabilitiesReadRepository
	UIAvailabilitiesWriteRepository
	UIQuestionsRepository
	QuestionReminderRepository
	UIThreadAdminRepository
	GetUserProfile(ctx context.Context, userID int64) (UIUserProfile, error)
	GetForYou(ctx context.Context, userID int64, platformAdmin bool, now time.Time) (UIForYouData, error)
	GetOverviewCounts(ctx context.Context, userID int64, onlineSince time.Time) (UIOverviewCounts, error)
	GetNetworkGraph(ctx context.Context, userID int64, since time.Time, onlineSince time.Time) (UINetworkGraph, error)
	ListActivity(ctx context.Context, userID int64, platformAdmin bool, filter UIActivityFilter) ([]UIActivityEntry, error)
}
