package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// OrchestrationRepository manages durable orchestration state: tool accounts,
// machine installations, quota windows and history, connector actions, and
// session handoffs.
type OrchestrationRepository interface {
	ConnectorBatchRepository
	ConnectorDeliveryParityRepository
	CompactionLifecycleRepository
	HandoffRepository
	InstallationAccountsRepository
	LaunchApprovalRepository
	LevelsPanelRepository
	OrchestrationAuthzRepository
	OrchestrationLevelRepository
	PermissionWaitRepository
	PermissionRequestLifecycleRepository
	ProjectMarksRepository
	SecretReceiptRepository
	ThreadZDRRepository
	WarmHibernateHandoffRepository
	AccountMergeRepository

	// Tool accounts and quotas.
	UpsertToolAccount(ctx context.Context, acc domain.ToolAccount) (domain.ToolAccount, error)
	// ClaimAccountTrial takes the single trial of a free account (domain/free_trial.go)
	// until a moment, in one statement: false when another launch holds it.
	ClaimAccountTrial(ctx context.Context, accountID int64, now, until time.Time) (bool, error)
	ListToolAccountsByOwner(ctx context.Context, ownerUserID int64) ([]domain.ToolAccount, error)
	GetToolAccountByOwnerAndProvider(ctx context.Context, ownerUserID int64, provider string) (domain.ToolAccount, error)
	UpsertQuota(ctx context.Context, ownerUserID int64, q domain.QuotaWindow) (domain.QuotaWindow, error)
	ListQuotasByOwner(ctx context.Context, ownerUserID int64) ([]domain.QuotaWindow, error)
	ListOpenSessionsForArbitration(ctx context.Context, ownerUserID int64) ([]domain.ArbitrationSession, error)
	GetUserAutoSwitchOnUnavailable(ctx context.Context, userID int64) (bool, error)

	// Machine tool installations with SemVer compatibility metadata.
	UpsertInstallation(ctx context.Context, inst domain.Installation) (domain.Installation, error)
	ListInstallationsByMachine(ctx context.Context, machineID int64) ([]domain.Installation, error)
	ListInstallationsByOwner(ctx context.Context, ownerUserID int64) ([]domain.Installation, error)
	FindInstallationByMachineAndTool(ctx context.Context, machineID int64, tool string) (domain.Installation, error)

	// Connector actions.
	CreateLaunchThread(ctx context.Context, ownerUserID int64, actor domain.Actor, subject, goal, access string, now time.Time) (int64, error)
	PostLaunchBriefMessage(ctx context.Context, threadID, ownerUserID int64, actor domain.Actor, brief, summary string, now time.Time) (int64, error)
	PostThreadSystemMessage(ctx context.Context, threadID int64, content, event string, eventData []byte, now time.Time) (int64, error)
	CreateAction(ctx context.Context, a domain.Action) (domain.Action, error)
	GetActionByID(ctx context.Context, id int64) (domain.Action, error)
	GetActionOwnership(ctx context.Context, actionID int64) (machineID int64, ownerUserID int64, err error)
	ClaimPendingActionsForMachine(ctx context.Context, machineID int64, limit int) ([]domain.Action, error)
	CompleteAction(ctx context.Context, actionID int64, state string, result []byte, finishedAt time.Time) (domain.Action, error)
	FailSpawnAction(ctx context.Context, actionID int64, result []byte, now time.Time) (bool, error)
	SessionHasWritten(ctx context.Context, sessionID int64) (bool, error)
	ThreadForWakeFailure(ctx context.Context, sessionID int64) (int64, error)
	FindUnattachedSpawnActionBySessionKey(ctx context.Context, machineID int64, sessionKey string) (domain.Action, error)
	FindSpawnActionForSession(ctx context.Context, sessionID, machineID int64, sessionKey string) (domain.Action, error)
	// FindAliveChainLaunch returns the newest Odea-chosen launch of the same
	// requester, thread and role whose chain is still alive (#1007 C): a launch
	// requested or in progress, or a finished one whose session is open and has
	// not finished its first turn.
	FindAliveChainLaunch(ctx context.Context, requesterKind string, requesterAgentID, requesterSessionID *int64, threadID int64, role string, now time.Time) (domain.Action, bool, error)
	AttachSessionToSpawnAction(ctx context.Context, actionID, sessionID int64) (bool, error)
	LinkAvailabilityLiaison(ctx context.Context, availabilityID, sessionID int64) error
	AutoJoinSpawnedSession(ctx context.Context, threadID, agentID, sessionID int64, addedBy *int64, briefMessageID int64, systemContent string, eventData []byte, now time.Time) (bool, int64, error)

	// Session handoffs.
	CreateHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error)
	GetHandoffByID(ctx context.Context, id int64) (domain.Handoff, error)
	GetHandoffByActionID(ctx context.Context, actionID int64) (domain.Handoff, error)
	GetActiveHandoffBySession(ctx context.Context, sessionID int64) (domain.Handoff, error)
	ListHandoffsByOwner(ctx context.Context, ownerUserID int64, includeSeen bool, limit int) ([]domain.Handoff, error)
	MarkHandoffSeen(ctx context.Context, handoffID int64, ownerUserID int64, seenAt time.Time) (domain.Handoff, error)
	UpdateHandoffNoteAndLaunch(ctx context.Context, handoffID int64, note string, actionID int64, depositedAt time.Time) (domain.Handoff, error)
	CompleteHandoffAttachment(ctx context.Context, handoffID, predecessorSessionID, successorAgentID, successorSessionID int64, relayContent string, relayEventData []byte, now time.Time) (bool, []domain.HandoffTransferredThread, error)
	SetAbandonedHandoffSuccessor(ctx context.Context, handoffID, successorSessionID int64) error
	GetSessionAutoHandoffGuard(ctx context.Context, sessionID int64) (domain.AutoHandoffGuard, error)
	InsertSessionBreadcrumb(ctx context.Context, toAgent int64, toSession *int64, kind, line string, now time.Time) (int64, error)

	// Connector configuration, folders, and inventory choices.
	ListInventoryChoicesByMachine(ctx context.Context, machineID int64) ([]domain.InventoryChoice, error)
	UpsertInventoryChoice(ctx context.Context, c domain.InventoryChoice) (domain.InventoryChoice, error)
	ListMachineFolders(ctx context.Context, machineID int64, limit int) ([]string, error)

	// Session metrics, activity minutes, auto-successor settings, and served welcomes.
	GetSessionTokenBaseline(ctx context.Context, sessionID int64) (*domain.SessionTokenBaseline, error)
	UpsertSessionMetrics(ctx context.Context, rec domain.SessionMetricRecord) error
	UpsertActivityMinute(ctx context.Context, rec domain.ActivityMinuteRecord) error
	GetUserAutoSuccessorConfig(ctx context.Context, userID int64) (domain.UserAutoSuccessorConfig, error)
	UpsertServedWelcome(ctx context.Context, sw domain.ServedWelcome) (domain.ServedWelcome, error)
	GetSessionRepositoryInfo(ctx context.Context, sessionID int64) (domain.SessionRepositoryInfo, error)
	MarkSessionEndPrompted(ctx context.Context, sessionID int64, now time.Time) (bool, error)
	GetRepositoryEndContext(ctx context.Context, sessionID int64, authorLabel string) (domain.RepositoryEndContext, error)

	// Tool connections, permissions, reconnect streams, and token rotation.
	UpsertToolConnection(ctx context.Context, tc domain.ToolConnection) (domain.ToolConnection, error)
	ListToolConnectionsByMachine(ctx context.Context, machineID int64) ([]domain.ToolConnection, error)
	UpsertPermissionRequest(ctx context.Context, pr domain.PermissionRequest) (domain.PermissionRequest, error)
	GetPermissionRequest(ctx context.Context, requestID string) (domain.PermissionRequest, error)
	GetPermissionOwner(ctx context.Context, requestID string) (ownerUserID int64, err error)
	DecidePermissionRequest(ctx context.Context, requestID, state, decision, reason, decidedBy string, now time.Time) (domain.PermissionRequest, error)
	ClosePermissionRequest(ctx context.Context, requestID string, machineID int64, state, reason string, now time.Time) (bool, error)
	RecordAuditLog(ctx context.Context, entry domain.AuditLogEntry) error
	GetMachineOwnership(ctx context.Context, machineID int64) (ownerUserID int64, retired bool, err error)
	UpsertReconnectStream(ctx context.Context, rs domain.ReconnectStream) (domain.ReconnectStream, error)
	GetActiveReconnectStreamForMachine(ctx context.Context, machineID int64) (domain.ReconnectStream, error)
	GetReconnectStreamByID(ctx context.Context, id string) (domain.ReconnectStream, error)
	UpdateReconnectStreamStep(ctx context.Context, id string, machineID int64, step, url, userCode string, awaitingCode *bool, message string, now time.Time) (domain.ReconnectStream, error)
	GetActiveMachineToken(ctx context.Context, machineID int64) (domain.MachineToken, error)
	GetMachineTokenByHash(ctx context.Context, machineID int64, tokenHash string) (domain.MachineToken, error)
	RotateMachineToken(ctx context.Context, machineID, tokenID int64, newTokenHash string, now time.Time) (domain.MachineToken, error)

	// Connector delivery stream, claims, cursors, and turn waits.
	ClaimSessionDelivery(ctx context.Context, sessionID, machineID int64, deliverer string, now time.Time) (domain.SessionDeliverer, error)
	ReleaseSessionDelivery(ctx context.Context, sessionID, machineID int64) error
	GetDeliverySessionState(ctx context.Context, sessionID int64) (domain.DeliverySessionState, error)
	GetDeliverySessionStates(ctx context.Context, sessionIDs []int64) (map[int64]domain.DeliverySessionState, error)
	UpdateDeliveryHeartbeat(ctx context.Context, sessionID int64, blocked *string, now time.Time) error
	// SetTurnFailureBlockage records a failed turn on the session: author
	// 'turn'. ClearTurnBlockage clears only a 'turn' state (no-op otherwise):
	// only a turn that really succeeds lifts a turn failure.
	SetTurnFailureBlockage(ctx context.Context, sessionID int64, cause, kind string, now time.Time) error
	ClearTurnBlockage(ctx context.Context, sessionID int64) error
	FetchUndeliveredItems(ctx context.Context, st domain.DeliverySessionState, afterMsgID, afterBCID int64, limit int) ([]domain.DeliveryItem, error)
	AdvanceDeliveryCursor(ctx context.Context, sessionID int64, msgCursor, bcCursor int64, mode string, now time.Time) (int64, int64, error)
	CreateTurnWait(ctx context.Context, sessionID, threadID, lineID int64, messageIDs []int64, since, now time.Time) (domain.TurnWait, error)
	GetTurnWait(ctx context.Context, sessionID, lineID int64) (domain.TurnWait, error)
	MarkTurnWaitDelivered(ctx context.Context, sessionID, lineID int64, now time.Time) (bool, error)
}

// OrchestrationAuthzRepository provides authorization and session-lifecycle
// queries used by launch, termination, handoff ZDR checks, and dead-session
// closure.
type OrchestrationAuthzRepository interface {
	IsLiaisonSession(ctx context.Context, sessionID int64) (bool, error)
	TakesPartInTeamThread(ctx context.Context, sessionID int64) (bool, error)
	GetSessionLineage(ctx context.Context, sessionID int64) ([]int64, error)
	GetSessionTerminationState(ctx context.Context, sessionID int64) (domain.SessionTerminationState, error)
	RemoveSessionFromOpenThreads(ctx context.Context, sessionID int64) error
}

// LaunchApprovalRepository loads the human message an agent cites to launch
// the max tier (--approved-by), with whether the launcher (agentID, and
// sessionID when set) participates in that message's thread. A missing
// message returns a LaunchApproval with Found false, not an error.
//
// ConsumeLaunchApproval spends the message for one max launch (purpose
// "spawn" with actionID, or "handoff" with handoffID) in the caller's
// transaction; it returns false when the message was already spent.
type LaunchApprovalRepository interface {
	GetLaunchApproval(ctx context.Context, messageID, launcherAgentID int64, launcherSessionID *int64) (domain.LaunchApproval, error)
	ConsumeLaunchApproval(ctx context.Context, messageID int64, purpose string, actionID, handoffID, agentID, sessionID *int64, now time.Time) (bool, error)
}

// OrchestrationLevelRepository provides persistence for per-user cognitive tier
// overrides (user_level_overrides), per-level model choices
// (user_level_model_choices, #838) and automatic arbitration audit entries
// (arbitration_audit_log).
type OrchestrationLevelRepository interface {
	ListUserLevelOverrides(ctx context.Context, ownerUserID int64) ([]domain.UserLevelOverride, error)
	ListUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.UserLevelOverride, error)
	UpsertUserLevelOverrides(ctx context.Context, ownerUserID int64, overrides []domain.UserLevelOverride, resetKeys [][3]string, now time.Time) error
	ListUserLevelModelChoices(ctx context.Context, ownerUserID int64) ([]domain.LevelModelChoice, error)
	ListUserLevelModelChoicesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.LevelModelChoice, error)
	UpsertUserLevelModelChoices(ctx context.Context, ownerUserID int64, choices []domain.LevelModelChoice, resetKeys []LevelChoiceKey, now time.Time) error
	RecordArbitrationDecision(ctx context.Context, entry domain.ArbitrationAuditEntry) error
}

// LevelChoiceKey identifies one per-level model choice row (#838) for reset
// ("restore Odea's default"): tool, provider ("" wildcard) and level rank.
type LevelChoiceKey struct {
	Tool     string
	Provider string
	Rank     int
}

// InstallationAccountsRepository manages N:M bindings between machine tool
// installations and tool accounts (installation_accounts).
type InstallationAccountsRepository interface {
	UpsertInstallationAccount(ctx context.Context, ia domain.InstallationAccount) error
	SyncInstallationAccounts(ctx context.Context, installationID int64, accounts []domain.InstallationAccount) error
	ListInstallationAccountsByInstallationIDs(ctx context.Context, installationIDs []int64) (map[int64][]domain.InstallationAccount, error)
}

// LevelsPanelRepository reads what the levels panel of the web interface shows
// beside the arbitration itself: past quota measures, latest launches and
// handoffs, open sessions.
type LevelsPanelRepository interface {
	ListQuotaHistorySince(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.QuotaWindow, error)
	ListRecentLaunches(ctx context.Context, ownerUserID int64, limit int) ([]domain.LevelsPanelLaunch, error)
	ListRecentHandoffs(ctx context.Context, ownerUserID int64, limit int) ([]domain.LevelsPanelHandoff, error)
	ListOpenSessionModels(ctx context.Context, ownerUserID int64) ([]domain.LevelsPanelSession, error)
}
