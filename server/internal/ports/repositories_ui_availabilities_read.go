package ports

import (
	"context"
	"time"
)

// UIAvailabilityRow represents a single availability grant with its agent, team, and optional liaison session.
type UIAvailabilityRow struct {
	ID               int64
	AgentID          int64
	AgentName        string
	MachineName      string
	TeamID           int64
	TeamName         string
	OrgName          string
	Direction        string
	ExpiresAt        *time.Time
	GrantedAt        time.Time
	UpdatedAt        *time.Time
	LiaisonSessionID *int64
	LiaisonCode      *string
	LiaisonRole      *string
	LiaisonEnded     *time.Time
}

// UIAvailabilityScopeRow holds the agent and team scope for an availability activity query.
type UIAvailabilityScopeRow struct {
	AgentID  int64
	TeamID   int64
	TeamName string
	OrgName  string
}

// UIAnnouncementTakeRow represents a take/release event on a team announcement.
type UIAnnouncementTakeRow struct {
	MessageID       int64
	AgentID         int64
	OwnerUserID     int64
	AgentType       string
	TakenAt         time.Time
	ReleasedAt      *time.Time
	ReleasedReason  *string
	LiaisonThreadID *int64
	AgentName       string
	OwnerName       *string
}

// UIAnnouncementRow represents a team announcement message and its author metadata.
type UIAnnouncementRow struct {
	MessageID     int64
	ThreadID      int64
	Subject       string
	AuthorAgent   *int64
	AuthorOwnerID int64
	AuthorType    string
	AuthorName    string
	AuthorOwner   *string
	CreatedAt     time.Time
	Excerpt       string
}

// UITeamMembershipView holds a team's display name and organization name for a verified member.
type UITeamMembershipView struct {
	TeamName string
	OrgName  string
}

// UITeamAgentRow represents an active agent availability in a team.
type UITeamAgentRow struct {
	AvailabilityID   int64
	AgentID          int64
	OwnerUserID      int64
	AgentName        string
	AgentType        string
	OwnerLogin       string
	OwnerName        string
	Direction        string
	ExpiresAt        *time.Time
	LiaisonSessionID *int64
	LiaisonEnded     *time.Time
}

// UIAvailabilitiesReadRepository provides read-only queries for UI availabilities, activity, and team agents.
type UIAvailabilitiesReadRepository interface {
	GetAvailabilityByID(ctx context.Context, userID, availabilityID int64) (UIAvailabilityRow, error)
	ListAvailabilitiesByUser(ctx context.Context, userID int64) ([]UIAvailabilityRow, error)
	GetAvailabilityActivityScope(ctx context.Context, userID, availabilityID int64) (UIAvailabilityScopeRow, error)
	ListTeamAnnouncementTakes(ctx context.Context, teamID int64) ([]UIAnnouncementTakeRow, error)
	ListTeamAnnouncements(ctx context.Context, teamID int64) ([]UIAnnouncementRow, error)
	GetTeamMembershipForAgents(ctx context.Context, teamID, userID int64) (UITeamMembershipView, error)
	ListActiveTeamAgents(ctx context.Context, teamID int64, now time.Time) ([]UITeamAgentRow, error)
}
