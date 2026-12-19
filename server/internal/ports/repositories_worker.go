package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// WorkerWakeupRow holds a scheduled wakeup row joined with its thread and setter
// metadata, claimed atomically with FOR UPDATE SKIP LOCKED.
type WorkerWakeupRow struct {
	ID              int64
	ThreadID        int64
	Number          int
	Body            string
	FirstFireAt     time.Time
	IntervalSeconds *int
	Days            string
	EndsAt          time.Time
	NextFireAt      *time.Time
	FireCount       int
	SetByAgent      int64
	SetBySession    *int64
	SetByHandle     string
	ThreadState     string
	ThreadScope     string
	ThreadOwnerID   *int64
	ThreadTeamID    *int64
}

// WorkerThreadAudience lists the event fan-out targets for a thread.
type WorkerThreadAudience struct {
	ThreadID    int64
	OwnerUserID *int64
	TeamID      *int64
	MachineIDs  []int64
	UserIDs     []int64
}

// WorkerGatewayRow holds a non-revoked gateway candidate for warning or expiry.
type WorkerGatewayRow struct {
	ID            int64
	ThreadID      int64
	Name          string
	AgentID       int64
	CreatedAt     time.Time
	ExpiresAt     time.Time
	ActivatedAt   *time.Time
	ThreadState   string
	ThreadOwnerID *int64
	ThreadTeamID  *int64
}

// WorkerSecretCandidate holds a pending secret with recipient completion state.
type WorkerSecretCandidate struct {
	ID             int64
	MessageID      int64
	ThreadID       int64
	ExpiresAt      time.Time
	MessageDeleted bool
	TotalCount     int
	ReceivedCount  int
	OpenPending    int
}

// WorkerHeldMessages is what a session did not receive: the date of the latest message
// or wake-up, and the threads it is in where one is held.
type WorkerHeldMessages struct {
	Since     time.Time
	ThreadIDs []int64
}

// WorkerCreditSession holds an open non-human session evaluated by credit failover.
type WorkerCreditSession struct {
	SessionID        int64
	AgentID          int64
	AgentName        string
	AgentType        string
	MachineID        int64
	MachineName      string
	OwnerUserID      int64
	Code             string
	Role             string
	Adapter          string
	ToolAccountID    *int64
	Model            string
	Reasoning        string
	Repo             string
	CWD              string
	SessionKey       string
	StartedAt        time.Time
	LastOwnMessageAt *time.Time
	// WaitingSince dates the latest message or wake-up the session has not
	// answered, WaitingThreadIDs the threads it is in where one waits.
	WaitingSince       *time.Time
	WaitingThreadIDs   []int64
	HasActiveHandoff   bool
	ActiveHandoffID    *int64
	ActiveHandoffState string
	AlreadyRelayed     bool
	// CreditSwitchedLineage: the session, or one it succeeds, was already
	// switched on exhausted credit.
	CreditSwitchedLineage bool
	HasPendingTerminate   bool
	AbandonedAutoCount    int
	LastAbandonedAt       *time.Time
	LastGlobalAutoAt      *time.Time
	HasHumanThread        bool
	LaunchedByAgora       bool
	LaunchOriginThreadID  *int64
	LaunchBrief           string
	// NeverWorked: the session never wrote a message and never finished a turn
	// (no own non-system message, no token request recorded). Only such a session
	// is ended by the duplicate-relaunch rule (#1007).
	NeverWorked bool
	// ChainRunning: an Odea-chosen launch of this session is still alive (a
	// launch requested or in progress, or a finished one whose session has not
	// finished its first turn). The relay leaves such sessions alone (#1007 C).
	ChainRunning bool
	// TurnCutAt dates the failed turn of kind quota the session has not got over
	// (nil when its last turn ended normally); TurnWaitUntil, the time it waits for
	// when the limit lifts within minutes.
	TurnCutAt     *time.Time
	TurnWaitUntil *time.Time
	// WorkThreadIDs: the open threads the session takes part in, latest first —
	// where a line or a wake-up reaches it, whatever the launch origin.
	WorkThreadIDs []int64
	// LaunchParams are the parameters of the session's last launch action (model,
	// effort, level), nil when it has none.
	LaunchParams []byte
}

// WorkerThreadlessSession holds a spawned session with no open threads, either
// open or asleep in a warm hibernation.
type WorkerThreadlessSession struct {
	SessionID             int64
	AgentID               int64
	AgentName             string
	MachineID             int64
	MachineName           string
	Code                  string
	Role                  string
	Adapter               string
	AgentType             string
	SessionKey            string
	PID                   *int
	CWD                   string
	WithoutThreadWarnedAt *time.Time
	LastActivityAt        *time.Time
	StartedAt             time.Time
	LaunchOriginThreadID  *int64
	HasOpenTerminate      bool
	HasActiveHandoff      bool
	IsLiaison             bool
	// Sleeping is set when the session went to sleep in a warm hibernation:
	// ended, holding a hibernated handoff, no process runs for it.
	Sleeping bool
}

// WorkerSilentLaunch holds a completed spawn action with no attached session.
type WorkerSilentLaunch struct {
	ActionID       int64
	OriginThreadID *int64
	MachineName    string
	Parameters     []byte
	FinishedAt     time.Time
}

// WorkerPendingFiling holds a filed deck_read awaiting its grouped breadcrumb.
type WorkerPendingFiling struct {
	UserID       int64
	UserName     string
	DeckID       int64
	DeckTitle    string
	DeckAudience string
	// CreatedSession deposited the deck; nil when no session did.
	CreatedSession *int64
	ThreadID       int64
	ThreadSubject  string
	ThreadState    string
	FiledAt        time.Time
	FiledComment   string
}

// WorkerFreshnessThread holds a thread eligible for cold-closing or archiving.
type WorkerFreshnessThread struct {
	ID             int64
	State          string
	OwnerUserID    *int64
	TeamID         *int64
	LastActivityAt time.Time
	ClosedAt       *time.Time
}

// WorkerThreadPresence: the presence facts of one open thread.
type WorkerThreadPresence struct {
	ThreadID int64
	Facts    domain.ThreadPresenceFacts
}

// WorkerExpiredSession holds an idle session expired during a sweeper pass.
type WorkerExpiredSession struct {
	SessionID   int64
	AgentID     int64
	AgentName   string
	MachineName string
	Code        string
	Role        string
}

// WorkerOrphanAction holds an open action evaluated for orphan expiration.
type WorkerOrphanAction struct {
	ID                   int64
	Type                 string
	State                string
	TargetSessionID      *int64
	TargetInstallationID *int64
	OriginThreadID       *int64
	MachineName          string
	Parameters           []byte
	Result               []byte
	RequestedAt          time.Time
}

// WorkerActiveHandoff holds an active handoff evaluated for timeout or abort.
type WorkerActiveHandoff struct {
	ID           int64
	SessionID    int64
	AgentID      int64
	State        string
	ActionID     *int64
	ActionState  string
	ActionResult []byte
	SessionEnded bool
	DueAt        *time.Time
	TriggerKind  string
}

// WorkerPendingHandoffEnd holds a completed handoff waiting for a gentle end.
type WorkerPendingHandoffEnd struct {
	ID                 int64
	SessionID          int64
	AgentID            int64
	MachineID          int64
	Adapter            string
	AgentType          string
	SessionKey         string
	Code               string
	PID                *int
	CWD                string
	SuccessorSessionID *int64
	SessionEnded       bool
	WaitEndsAt         time.Time
	LaunchedByAgora    bool
	OriginThreadID     *int64
}

// WorkerPendingInvitation holds a due pending invitation.
type WorkerPendingInvitation struct {
	ID             int64
	ThreadID       int64
	AgentID        int64
	AgentHandle    string
	InvitedByKind  string
	InvitedByLabel string
	ThreadState    string
	CreatedAt      time.Time
	ExpiresAt      time.Time
}

// WorkerExpiredAvailability holds an expired team availability.
type WorkerExpiredAvailability struct {
	ID        int64
	AgentID   int64
	AgentName string
	TeamID    int64
	TeamName  string
	GrantedBy int64
	OwnerName string
	ExpiresAt time.Time
}

// WorkerPurgeCounts reports row counts deleted by retention purges.
type WorkerPurgeCounts struct {
	ActivityMinutes int64
	AuthRefusals    int64
	UILogins        int64
	ConductEvents   int64
	WriteRefusals   int64
	CommandUsage    int64
}

// WorkerActiveSession holds an open non-human session evaluated by the stuck-session detector.
type WorkerActiveSession struct {
	SessionID        int64
	Code             string
	AgentName        string
	AgentType        string
	MachineName      string
	Adapter          string
	StartedAt        time.Time
	LastOwnMessageAt *time.Time
}

// WorkerRepository defines all durable PostgreSQL operations required by the
// background worker loops and periodic sweeper.
type WorkerRepository interface {
	CreditAntiCascadeRepository
	ProjectMarksRepository
	ThreadZDRNoticeRepository
	WarmHibernateWorkerRepository
	WorkerCompactionSweeper
	WorkerPermissionSweeper

	// Multi-instance coordination using PostgreSQL advisory locks.
	// Acquires a session-scoped advisory lock on a dedicated pooled connection,
	// runs fn, and guarantees unlock on return. Returns acquired=false when
	// another instance holds the lock.
	WithAdvisoryLock(ctx context.Context, lockKey int64, fn func(ctx context.Context) error) (bool, error)

	// Shared thread helpers.
	InsertSystemMessage(ctx context.Context, threadID int64, content, event string, eventData []byte, causedByAgent, causedBySession *int64, now time.Time) (int64, bool, error)
	GetThreadAudience(ctx context.Context, threadID int64) (WorkerThreadAudience, error)
	InsertBreadcrumb(ctx context.Context, toAgent int64, toSession, threadID *int64, kind, line string, fromAgent *int64, now time.Time) (int64, error)

	// 1. Wakeups loop.
	ListWakeupsOnClosedThreads(ctx context.Context) ([]WorkerWakeupRow, error)
	ClaimDueWakeups(ctx context.Context, now time.Time, limit int) ([]WorkerWakeupRow, error)
	CountWakeupRecipients(ctx context.Context, threadID int64) (int, error)
	MarkWakeupFired(ctx context.Context, id int64, msgID int64, listeningCount int, nextFireAt *time.Time, state, endReason string, now time.Time) error
	StopWakeup(ctx context.Context, id int64, state, endReason string, now time.Time) (bool, error)

	// 2. Gateways loop.
	ListGatewaysToWatch(ctx context.Context, horizon, since time.Time) ([]WorkerGatewayRow, error)
	GatewayNoticeAlreadyPosted(ctx context.Context, threadID, gatewayID int64, stage string, deadline time.Time) (bool, error)

	// 3. Secrets loop.
	ListPendingSecrets(ctx context.Context) ([]WorkerSecretCandidate, error)
	EraseSecret(ctx context.Context, secretID int64, reason string, now time.Time) (bool, error)

	// 4. Unavailability failover loop.
	ListToolAccountOwners(ctx context.Context) ([]int64, error)
	GetOwnerAutoSwitchOnUnavailable(ctx context.Context, ownerUserID int64) (bool, error)
	ListOwnerToolAccounts(ctx context.Context, ownerUserID int64) ([]domain.ToolAccount, error)
	ListOwnerQuotas(ctx context.Context, ownerUserID int64) ([]domain.QuotaWindow, error)
	ListOwnerInstallations(ctx context.Context, ownerUserID int64) ([]domain.Installation, error)
	ListUserLevelOverrides(ctx context.Context, ownerUserID int64) ([]domain.UserLevelOverride, error)
	ListUserLevelModelChoices(ctx context.Context, ownerUserID int64) ([]domain.LevelModelChoice, error)
	ListRecentProviderLaunchOutcomes(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.ProviderLaunchOutcome, error)
	// CountLaterThreadLaunches counts one owner's spawn/launch actions in a thread
	// under a role, requested after a moment, excluding one action (the session's own
	// launch) — the duplicate-relaunch test of #1007.
	CountLaterThreadLaunches(ctx context.Context, ownerUserID, threadID int64, role string, after time.Time, excludeActionID int64) (int, error)
	ListHeldMessages(ctx context.Context, ownerUserID int64, since time.Time) (map[int64]WorkerHeldMessages, error)
	// ListOpenCreditSessions lists the owner's open non-human sessions; aliveCutoff
	// is now minus domain.ChainAliveMaxAge, the backstop of the chain-alive rule.
	ListOpenCreditSessions(ctx context.Context, ownerUserID int64, aliveCutoff time.Time) ([]WorkerCreditSession, error)
	// ListLineageLeftAccounts lists the accounts the session's lineage was moved away
	// from by an automatic credit switch since a moment (domain.LeftAccountsTried).
	ListLineageLeftAccounts(ctx context.Context, sessionID int64, since time.Time) ([]domain.LeftAccount, error)
	// SetSessionTurnWait dates the wait of a session whose turn a usage limit cut
	// and that waits for the limit to lift; ClearSessionTurnCut ends the cut once
	// the session was woken (the blockage text stays until a turn succeeds).
	SetSessionTurnWait(ctx context.Context, sessionID int64, until time.Time) error
	ClearSessionTurnCut(ctx context.Context, sessionID int64) error
	CreateAutoHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error)
	UpdateHandoffRescueLaunch(ctx context.Context, handoffID int64, note string, actionID int64, now time.Time) (bool, error)
	CreateWorkerAction(ctx context.Context, a domain.Action) (domain.Action, error)
	FindSpawnActionForSession(ctx context.Context, sessionID, machineID int64, sessionKey string) (domain.Action, error)

	// 5. End-without-thread loop.
	ListThreadlessSessions(ctx context.Context) ([]WorkerThreadlessSession, error)
	SetSessionWithoutThreadWarnedAt(ctx context.Context, sessionID int64, now time.Time) (bool, error)
	ClearSessionWithoutThreadWarnedAt(ctx context.Context, sessionID int64) error
	ClearWithoutThreadWarnedForActiveThreadSessions(ctx context.Context) error

	// 6. Silent launches loop.
	ListSilentLaunches(ctx context.Context, olderThan, newerThan time.Time) ([]WorkerSilentLaunch, error)
	MarkSilentLaunchReported(ctx context.Context, actionID int64, now time.Time) (bool, error)

	// 7. Deck reading grouped breadcrumbs loop.
	// DoneSessionChain follows completed handoffs from a session to its successors.
	DoneSessionChain(ctx context.Context, sessionID int64) ([]domain.SessionChainLink, error)
	ListPendingFilings(ctx context.Context, olderThan time.Time) ([]WorkerPendingFiling, error)
	MarkFilingsSignalled(ctx context.Context, userID int64, deckIDs []int64, now time.Time) error

	// 8. Sweeper: thread freshness.
	ListThreadsDueForColdClose(ctx context.Context, cutoff time.Time) ([]WorkerFreshnessThread, error)
	ColdCloseThread(ctx context.Context, threadID int64, cutoff, now time.Time) (bool, error)
	// ListThreadPresenceFacts reads, for each open thread (or only onlyThreadID
	// when non-zero), what the no-agent close rule needs (domain.ShouldCloseForNoAgent).
	ListThreadPresenceFacts(ctx context.Context, onlyThreadID int64) ([]WorkerThreadPresence, error)
	// CloseThreadNoAgent closes an open thread with reason no_agent.
	CloseThreadNoAgent(ctx context.Context, threadID int64, now time.Time) (bool, error)
	// StopThreadWakeups ends the active wake-ups of a thread and returns them.
	StopThreadWakeups(ctx context.Context, threadID int64, reason string, now time.Time) ([]domain.CancelledWakeup, error)
	ListThreadsDueForArchive(ctx context.Context, cutoff time.Time) ([]WorkerFreshnessThread, error)
	ArchiveThread(ctx context.Context, threadID int64, now time.Time) (bool, error)

	// 9. Sweeper: idle sessions.
	ExpireIdleSessions(ctx context.Context, defaultCutoff time.Time, byAdapter map[string]time.Time, now time.Time) ([]WorkerExpiredSession, error)
	RemoveExpiredSessionFromThreads(ctx context.Context, sess WorkerExpiredSession, now time.Time) ([]int64, error)

	// 10. Sweeper: orphan actions.
	ListOpenActions(ctx context.Context) ([]WorkerOrphanAction, error)
	FailOrphanAction(ctx context.Context, actionID int64, expectedState string, result []byte, now time.Time) (bool, error)
	AbandonHandoffByLaunchAction(ctx context.Context, actionID int64, reason string, now time.Time) (int64, bool, error)
	MarkHandoffEndFailedByAction(ctx context.Context, actionID int64) error

	// 11. Sweeper: handoffs expiration & gentle end.
	ListActiveHandoffs(ctx context.Context) ([]WorkerActiveHandoff, error)
	AbandonHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error)
	SilentlyCancelHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error)
	ListPendingHandoffEnds(ctx context.Context) ([]WorkerPendingHandoffEnd, error)
	CompletePendingHandoffEnd(ctx context.Context, handoffID int64, endMode string, endActionID *int64) (bool, error)

	// 12. Sweeper: pending invitations.
	ListDuePendingInvitations(ctx context.Context, now time.Time) ([]WorkerPendingInvitation, error)
	ExpirePendingInvitation(ctx context.Context, id int64, now time.Time) (bool, error)

	// 13. Sweeper: availabilities.
	ListExpiredAvailabilities(ctx context.Context, now time.Time) ([]WorkerExpiredAvailability, error)
	ExpireAvailability(ctx context.Context, av WorkerExpiredAvailability, now time.Time) ([]int64, bool, error)

	// 14. Sweeper: retention purges.
	PurgeOldRecords(ctx context.Context, activityCutoff, authCutoff time.Time, maxRowsPerTable int) (WorkerPurgeCounts, error)

	// 15. Sweeper: archive unattached carrier=false attachments older than 24h (never delete).
	ArchiveUnattachedAttachments(ctx context.Context, olderThan, now time.Time) (int64, error)

	// 16. Stuck-session detection.
	ListOpenSessionsForStuckCheck(ctx context.Context) ([]WorkerActiveSession, error)
}

// MessageNotReceivedCandidate is one open, online session whose thread
// receipts lag behind a message of one open thread, with the facts needed
// to judge the delivery lag (#1039).
type MessageNotReceivedCandidate struct {
	SessionID        int64
	AgentID          int64
	Code             string
	AgentName        string
	MachineName      string
	Adapter          string
	AgentType        string
	LastSeenAt       time.Time
	ThreadID         int64
	LaggingMessageID int64
	LaggingSince     time.Time
	ReceivedUpto     int64
	// InboxMsgCursor is the session's delivery cursor, advanced by
	// AdvanceDeliveryCursor when the connector takes a message (acknowledging
	// it at the same time). A message above the cursor
	// (LaggingMessageID > InboxMsgCursor) is delivered: delivered to a live
	// session's inbox, waiting to be served by the agent. A message at or
	// below the cursor has been taken.
	InboxMsgCursor int64
}

// CreditAntiCascadeRepository provides the read queries used by the credit
// failover loop for target cooldowns and database-backed pause notice
// deduplication (GH #412).
type CreditAntiCascadeRepository interface {
	ListRecentCreditSwitches(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.RecentCreditSwitch, error)
	CreditPauseNoticeAlreadyPosted(ctx context.Context, threadID int64, provider, resetCycle string) (bool, error)
}
