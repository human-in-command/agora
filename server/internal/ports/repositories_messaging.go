package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// MessagingRepository manages durable threads, participants, messages,
// requests, reactions, wakeups, decisions, breadcrumbs, and read receipts.
type MessagingRepository interface {
	// Identity and multi-org scope resolution.
	ListUserTeamIDs(ctx context.Context, userID int64) ([]int64, error)
	IsTeamMember(ctx context.Context, teamID, userID int64) (bool, error)
	HasActiveAvailability(ctx context.Context, agentID, teamID int64) (bool, error)
	HasActiveThreadAgentGrant(ctx context.Context, threadID, agentID int64) (bool, error)
	GrantThreadAgent(ctx context.Context, threadID, agentID, grantedBy int64, at time.Time) error
	RevokeThreadAgentGrants(ctx context.Context, threadID int64, revokedBy *int64, at time.Time) error
	UpsertTeamAvailability(ctx context.Context, agentID, teamID int64, direction string, grantedBy int64, liaisonSessionID *int64, at time.Time) error
	UsersShareTeam(ctx context.Context, userA, userB int64) (bool, error)
	ResolveAgentByHandle(ctx context.Context, ownerUserID int64, agentName, machineName string) (domain.Agent, string, error)
	ResolveTeamMemberAgentByHandle(ctx context.Context, teamID int64, agentName, machineName string) (domain.Agent, string, error)
	ResolveSessionByCode(ctx context.Context, ownerUserID int64, code string) (domain.SessionDetail, error)
	EnsureHumanAgent(ctx context.Context, user domain.User, now time.Time) (domain.Agent, error)
	GetAgentHandle(ctx context.Context, agentID int64) (string, error)
	GetAgentOwnerUserID(ctx context.Context, agentID int64) (int64, error)

	// Pending team agent invites.
	CreateOrReusePendingAgentInvite(ctx context.Context, inv domain.PendingAgentInvite) (domain.PendingAgentInvite, bool, error)
	GetPendingAgentInvite(ctx context.Context, inviteID int64) (domain.PendingAgentInvite, error)
	DecidePendingAgentInvite(ctx context.Context, inviteID int64, newState string, decidedBy int64, at time.Time) (bool, error)
	CancelPendingAgentInvitesForThread(ctx context.Context, threadID int64, at time.Time) error

	// Threads and participants.
	CreateThread(ctx context.Context, t domain.Thread) (domain.Thread, error)
	GetThread(ctx context.Context, threadID int64) (domain.Thread, error)
	LockThread(ctx context.Context, threadID int64) error
	ListThreads(ctx context.Context, filter domain.ThreadFilter) ([]domain.Thread, int, error)
	UpdateThreadLastActivity(ctx context.Context, threadID int64, lastMessageID *int64, at time.Time) error
	CloseThread(ctx context.Context, threadID int64, closedByAgentID int64, reason, conclusion string, at time.Time) (domain.Thread, error)
	ReopenThread(ctx context.Context, threadID int64, at time.Time) (domain.Thread, error)

	AddParticipant(ctx context.Context, p domain.ThreadParticipant) (domain.ThreadParticipant, bool, error)
	ListParticipants(ctx context.Context, threadID int64) ([]domain.ThreadParticipant, error)
	FindParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64) (domain.ThreadParticipant, bool, error)
	GetThreadMaxMessageID(ctx context.Context, threadID int64) (int64, error)

	// Messages and requests.
	CreateMessage(ctx context.Context, m domain.Message) (domain.Message, error)
	AttachFilesToMessage(ctx context.Context, threadID, messageID, authorAgentID int64, isOperator bool, attachmentIDs []int64) ([]domain.MessageFile, error)
	ListMessageFiles(ctx context.Context, messageIDs []int64) (map[int64][]domain.MessageFile, error)
	GetMessage(ctx context.Context, messageID int64) (domain.Message, error)
	ListMessages(ctx context.Context, filter domain.MessageFilter) ([]domain.Message, int, error)
	ListThreadRequests(ctx context.Context, threadID, readsFrom int64, state string, limit int, afterID, beforeID int64) ([]domain.Message, int, error)
	ListMyRequests(ctx context.Context, filter domain.MyRequestFilter) ([]domain.MyRequestItem, int, error)

	CreateRequestStatus(ctx context.Context, rs domain.RequestStatus) (domain.RequestStatus, error)
	ListRequestStatusesByMessages(ctx context.Context, messageIDs []int64) (map[int64][]domain.RequestStatus, error)
	GetRequestStatusForActor(ctx context.Context, messageID, agentID int64, sessionID *int64) (domain.RequestStatus, error)
	UpdateRequestStatus(ctx context.Context, id int64, startedAt *time.Time, etaMinutes *int, doneAt *time.Time, result *string) (domain.RequestStatus, error)
	CountPendingRequests(ctx context.Context, threadID int64) (int, error)

	// Reactions.
	AddReaction(ctx context.Context, r domain.Reaction) (domain.Reaction, bool, error)
	RemoveReaction(ctx context.Context, messageID int64, userID *int64, sessionID *int64, emoji string) (bool, error)
	ListReactionsByMessages(ctx context.Context, messageIDs []int64) (map[int64][]domain.Reaction, error)

	// Wakeups (including worker claim with FOR UPDATE SKIP LOCKED).
	CreateWakeup(ctx context.Context, w domain.Wakeup) (domain.Wakeup, error)
	ListWakeups(ctx context.Context, threadID int64, includeAll bool) ([]domain.Wakeup, error)
	WithdrawWakeup(ctx context.Context, threadID int64, number int, reason string, at time.Time) (domain.Wakeup, error)
	ClaimDueWakeups(ctx context.Context, now time.Time, limit int) ([]domain.Wakeup, error)

	// Governance, breadcrumbs, and read receipts.
	CreateDecision(ctx context.Context, d domain.Decision) (domain.Decision, error)
	CreateBreadcrumb(ctx context.Context, b domain.Breadcrumb) (domain.Breadcrumb, error)
	UpsertThreadReceipt(ctx context.Context, r domain.ThreadReceipt) error
	SeedThreadReceipt(ctx context.Context, r domain.ThreadReceipt) error

	// Participant removal, request withdrawal, and team announcement claims.
	RemoveParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64) (int64, error)
	CountThreadParticipants(ctx context.Context, threadID int64) (int, error)
	WithdrawRequest(ctx context.Context, messageID, withdrawnByAgentID int64, reason string, now time.Time) (domain.Message, error)
	CreateAnnouncement(ctx context.Context, messageID, teamID int64, now time.Time) error
	GetAnnouncementTeamID(ctx context.Context, messageID int64) (int64, error)
	TakeAnnouncement(ctx context.Context, messageID, agentID int64, sessionID *int64, now time.Time) (domain.AnnouncementTake, error)
	ReleaseAnnouncement(ctx context.Context, messageID, agentID int64, now time.Time) (domain.AnnouncementTake, error)
}
