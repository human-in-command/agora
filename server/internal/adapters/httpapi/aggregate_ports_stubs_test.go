package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Compile-time checks for newly embedded aggregate sub-ports on httpapi test stubs.
var (
	_ ports.ConnectorBatchRepository             = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.ConnectorDeliveryParityRepository    = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.CompactionLifecycleRepository        = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.LevelsPanelRepository                = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.PermissionWaitRepository             = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.PermissionRequestLifecycleRepository = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.ConnectorBatchRepository             = (*f1StubOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*f1StubOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*f1StubSessionRepo)(nil)
	_ ports.TeamContextRepository                = (*stubUIRepo)(nil)
	_ ports.HandoffRepository                    = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.WarmHibernateHandoffRepository       = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.OrchestrationAuthzRepository         = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.LaunchApprovalRepository             = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.OrchestrationLevelRepository         = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.InstallationAccountsRepository       = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.ProjectMarksRepository               = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.SecretReceiptRepository              = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.HandoffRepository                    = (*f1StubOrchRepo)(nil)
	_ ports.ConnectorDeliveryParityRepository    = (*f1StubOrchRepo)(nil)
	_ ports.WarmHibernateHandoffRepository       = (*f1StubOrchRepo)(nil)
	_ ports.OrchestrationAuthzRepository         = (*f1StubOrchRepo)(nil)
	_ ports.LaunchApprovalRepository             = (*f1StubOrchRepo)(nil)
	_ ports.OrchestrationLevelRepository         = (*f1StubOrchRepo)(nil)
	_ ports.InstallationAccountsRepository       = (*f1StubOrchRepo)(nil)
	_ ports.ProjectMarksRepository               = (*f1StubOrchRepo)(nil)
	_ ports.SecretReceiptRepository              = (*f1StubOrchRepo)(nil)
)

// --- *handoffHTTPStubOrchRepo ---

func (r *handoffHTTPStubOrchRepo) GetConnectorSessionGuards(context.Context, []int64) (map[int64]ports.ConnectorSessionGuard, error) {
	return map[int64]ports.ConnectorSessionGuard{}, nil
}

func (r *handoffHTTPStubOrchRepo) UpsertSessionMetricsBatch(context.Context, []domain.SessionMetricRecord) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) UpsertActivityMinutesBatch(context.Context, []domain.ActivityMinuteRecord) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) GetSessionContextUsed(context.Context, int64) (*int, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) CompleteOpenCompactionsForSession(context.Context, int64, int, int, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListQuotaHistorySince(context.Context, int64, time.Time) ([]domain.QuotaWindow, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListRecentLaunches(context.Context, int64, int) ([]domain.LevelsPanelLaunch, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListRecentHandoffs(context.Context, int64, int) ([]domain.LevelsPanelHandoff, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListOpenSessionModels(context.Context, int64) ([]domain.LevelsPanelSession, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) LockSessionRow(context.Context, int64) error { return nil }

func (r *handoffHTTPStubOrchRepo) ListOpenPermissionWaits(context.Context, int64) ([]domain.OpenPermissionWait, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) PermissionWaitExistsForKey(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) CreatePermissionWait(context.Context, int64, string, *domain.PermissionBlock, time.Time) (int64, error) {
	return 0, nil
}

func (r *handoffHTTPStubOrchRepo) SetPermissionWaitDescription(context.Context, int64, *domain.PermissionBlock) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) ClosePermissionWait(context.Context, int64, string, map[string]any, time.Time) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListOpenPermissionWaitCards(context.Context, int64) ([]ports.PermissionWaitCard, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListOpenPermissionRequestsForSession(context.Context, int64) ([]domain.PermissionRequest, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) MarkPermissionRequestDelivered(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListInventoryChoicesByMachine(context.Context, int64) ([]domain.InventoryChoice, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) BuildSessionThreadInventory(context.Context, int64, int64, time.Time) ([]domain.HandoffThreadInventory, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListAliveSpawnedSessions(context.Context, int64) ([]domain.HandoffLaunchedSession, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) GetSessionLastSpawnAction(context.Context, int64) (*domain.Action, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) GetSessionHandoffMetadata(context.Context, int64) (string, string, *int64, error) {
	return "", "", nil, nil
}

func (r *handoffHTTPStubOrchRepo) AbandonHandoff(context.Context, int64, string, time.Time) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) SilentlyCancelPendingHandoffNotes(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}

func (r *handoffHTTPStubOrchRepo) UpdateHandoffParameters(context.Context, int64, []byte) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) SetHandoffEnd(context.Context, int64, string, *int64) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) SetHandoffPendingEnd(context.Context, int64, time.Time) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) TakePendingHandoffEnd(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) GetPendingEndHandoffBySession(context.Context, int64) (domain.Handoff, error) {
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *handoffHTTPStubOrchRepo) GetHandoffReturnTimestamp(context.Context, int64) (*time.Time, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) GetSuccessorRecentReturn(context.Context, int64) (*time.Time, *time.Time, error) {
	return nil, nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListSilentDoneHandoffsByOwner(context.Context, int64, time.Time) ([]domain.Handoff, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) UpdateHandoffNoteAndHibernate(context.Context, int64, string, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *handoffHTTPStubOrchRepo) ListHibernatedHandoffIDsForThread(context.Context, int64, *int64) ([]int64, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ClaimHibernatedHandoffForLaunch(context.Context, int64, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *handoffHTTPStubOrchRepo) SetHandoffLaunchAction(context.Context, int64, int64) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *handoffHTTPStubOrchRepo) PostHandoffStageLines(context.Context, int64, string, []byte, time.Time) ([]domain.HandoffTransferredThread, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) IsLiaisonSession(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) TakesPartInTeamThread(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) GetSessionLineage(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) GetSessionTerminationState(context.Context, int64) (domain.SessionTerminationState, error) {
	return domain.SessionTerminationState{}, nil
}

func (r *handoffHTTPStubOrchRepo) RemoveSessionFromOpenThreads(context.Context, int64) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) GetLaunchApproval(context.Context, int64, int64, *int64) (domain.LaunchApproval, error) {
	return domain.LaunchApproval{}, nil
}

func (r *handoffHTTPStubOrchRepo) ConsumeLaunchApproval(context.Context, int64, string, *int64, *int64, *int64, *int64, time.Time) (bool, error) {
	return true, nil
}

func (r *handoffHTTPStubOrchRepo) ListUserLevelOverrides(context.Context, int64) ([]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListUserLevelOverridesByOwners(context.Context, []int64) (map[int64][]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListUserLevelModelChoices(context.Context, int64) ([]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) ListUserLevelModelChoicesByOwners(context.Context, []int64) (map[int64][]domain.LevelModelChoice, error) {
	return nil, nil
}


func (r *handoffHTTPStubOrchRepo) UpsertUserLevelOverrides(context.Context, int64, []domain.UserLevelOverride, [][3]string, time.Time) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) RecordArbitrationDecision(context.Context, domain.ArbitrationAuditEntry) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) UpsertInstallationAccount(context.Context, domain.InstallationAccount) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) SyncInstallationAccounts(context.Context, int64, []domain.InstallationAccount) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) ListInstallationAccountsByInstallationIDs(context.Context, []int64) (map[int64][]domain.InstallationAccount, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *handoffHTTPStubOrchRepo) UpdateDeliveryBlockageOnly(context.Context, int64, string, time.Time) error {
	return nil
}

func (r *handoffHTTPStubOrchRepo) GetMaxDeliveryIDs(context.Context) (int64, int64, error) {
	return 0, 0, nil
}

func (r *handoffHTTPStubOrchRepo) GetSessionSuccessorID(context.Context, int64) (*int64, error) {
	return nil, nil
}

func (r *handoffHTTPStubOrchRepo) HasOtherDeliveryClaimSince(context.Context, int64, time.Time, []int64) (bool, error) {
	return false, nil
}

func (r *handoffHTTPStubOrchRepo) MarkSecretsReceivedUpTo(context.Context, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

// --- *f1StubOrchRepo ---

func (r *f1StubOrchRepo) GetConnectorSessionGuards(context.Context, []int64) (map[int64]ports.ConnectorSessionGuard, error) {
	return map[int64]ports.ConnectorSessionGuard{}, nil
}

func (r *f1StubOrchRepo) UpsertSessionMetricsBatch(context.Context, []domain.SessionMetricRecord) error {
	return nil
}

func (r *f1StubOrchRepo) UpsertActivityMinutesBatch(context.Context, []domain.ActivityMinuteRecord) error {
	return nil
}

func (r *f1StubOrchRepo) GetSessionContextUsed(context.Context, int64) (*int, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) CompleteOpenCompactionsForSession(context.Context, int64, int, int, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListQuotaHistorySince(context.Context, int64, time.Time) ([]domain.QuotaWindow, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListRecentLaunches(context.Context, int64, int) ([]domain.LevelsPanelLaunch, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListRecentHandoffs(context.Context, int64, int) ([]domain.LevelsPanelHandoff, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListOpenSessionModels(context.Context, int64) ([]domain.LevelsPanelSession, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) LockSessionRow(context.Context, int64) error { return nil }

func (r *f1StubOrchRepo) ListOpenPermissionWaits(context.Context, int64) ([]domain.OpenPermissionWait, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) PermissionWaitExistsForKey(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) CreatePermissionWait(context.Context, int64, string, *domain.PermissionBlock, time.Time) (int64, error) {
	return 0, nil
}

func (r *f1StubOrchRepo) SetPermissionWaitDescription(context.Context, int64, *domain.PermissionBlock) error {
	return nil
}

func (r *f1StubOrchRepo) ClosePermissionWait(context.Context, int64, string, map[string]any, time.Time) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListOpenPermissionWaitCards(context.Context, int64) ([]ports.PermissionWaitCard, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListOpenPermissionRequestsForSession(context.Context, int64) ([]domain.PermissionRequest, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) MarkPermissionRequestDelivered(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListInventoryChoicesByMachine(context.Context, int64) ([]domain.InventoryChoice, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) BuildSessionThreadInventory(context.Context, int64, int64, time.Time) ([]domain.HandoffThreadInventory, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListAliveSpawnedSessions(context.Context, int64) ([]domain.HandoffLaunchedSession, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) GetSessionLastSpawnAction(context.Context, int64) (*domain.Action, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) GetSessionHandoffMetadata(context.Context, int64) (string, string, *int64, error) {
	return "", "", nil, nil
}

func (r *f1StubOrchRepo) AbandonHandoff(context.Context, int64, string, time.Time) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) SilentlyCancelPendingHandoffNotes(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}

func (r *f1StubOrchRepo) UpdateHandoffParameters(context.Context, int64, []byte) error {
	return nil
}

func (r *f1StubOrchRepo) SetHandoffEnd(context.Context, int64, string, *int64) error {
	return nil
}

func (r *f1StubOrchRepo) SetHandoffPendingEnd(context.Context, int64, time.Time) error {
	return nil
}

func (r *f1StubOrchRepo) TakePendingHandoffEnd(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) GetPendingEndHandoffBySession(context.Context, int64) (domain.Handoff, error) {
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *f1StubOrchRepo) GetHandoffReturnTimestamp(context.Context, int64) (*time.Time, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) GetSuccessorRecentReturn(context.Context, int64) (*time.Time, *time.Time, error) {
	return nil, nil, nil
}

func (r *f1StubOrchRepo) ListSilentDoneHandoffsByOwner(context.Context, int64, time.Time) ([]domain.Handoff, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) UpdateHandoffNoteAndHibernate(context.Context, int64, string, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *f1StubOrchRepo) ListHibernatedHandoffIDsForThread(context.Context, int64, *int64) ([]int64, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ClaimHibernatedHandoffForLaunch(context.Context, int64, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *f1StubOrchRepo) SetHandoffLaunchAction(context.Context, int64, int64) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *f1StubOrchRepo) PostHandoffStageLines(context.Context, int64, string, []byte, time.Time) ([]domain.HandoffTransferredThread, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) IsLiaisonSession(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) TakesPartInTeamThread(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) GetSessionLineage(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) GetSessionTerminationState(context.Context, int64) (domain.SessionTerminationState, error) {
	return domain.SessionTerminationState{}, nil
}

func (r *f1StubOrchRepo) RemoveSessionFromOpenThreads(context.Context, int64) error {
	return nil
}

func (r *f1StubOrchRepo) GetLaunchApproval(context.Context, int64, int64, *int64) (domain.LaunchApproval, error) {
	return domain.LaunchApproval{}, nil
}

func (r *f1StubOrchRepo) ConsumeLaunchApproval(context.Context, int64, string, *int64, *int64, *int64, *int64, time.Time) (bool, error) {
	return true, nil
}

func (r *f1StubOrchRepo) ListUserLevelOverrides(context.Context, int64) ([]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListUserLevelOverridesByOwners(context.Context, []int64) (map[int64][]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListUserLevelModelChoices(context.Context, int64) ([]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) ListUserLevelModelChoicesByOwners(context.Context, []int64) (map[int64][]domain.LevelModelChoice, error) {
	return nil, nil
}


func (r *f1StubOrchRepo) UpsertUserLevelOverrides(context.Context, int64, []domain.UserLevelOverride, [][3]string, time.Time) error {
	return nil
}

func (r *f1StubOrchRepo) RecordArbitrationDecision(context.Context, domain.ArbitrationAuditEntry) error {
	return nil
}

func (r *f1StubOrchRepo) UpsertInstallationAccount(context.Context, domain.InstallationAccount) error {
	return nil
}

func (r *f1StubOrchRepo) SyncInstallationAccounts(context.Context, int64, []domain.InstallationAccount) error {
	return nil
}

func (r *f1StubOrchRepo) ListInstallationAccountsByInstallationIDs(context.Context, []int64) (map[int64][]domain.InstallationAccount, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *f1StubOrchRepo) UpdateDeliveryBlockageOnly(context.Context, int64, string, time.Time) error {
	return nil
}

func (r *f1StubOrchRepo) GetMaxDeliveryIDs(context.Context) (int64, int64, error) {
	return 0, 0, nil
}

func (r *f1StubOrchRepo) GetSessionSuccessorID(context.Context, int64) (*int64, error) {
	return nil, nil
}

func (r *f1StubOrchRepo) HasOtherDeliveryClaimSince(context.Context, int64, time.Time, []int64) (bool, error) {
	return false, nil
}

func (r *f1StubOrchRepo) MarkSecretsReceivedUpTo(context.Context, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

// --- *f1StubSessionRepo ---

func (r *f1StubSessionRepo) ClaimAgentNews(context.Context, int64, int) (int, bool, error) {
	return 0, false, nil
}

func (r *f1StubSessionRepo) GetWelcomeSessionExtras(context.Context, int64) (ports.WelcomeSessionExtras, error) {
	return ports.WelcomeSessionExtras{}, nil
}

func (r *f1StubSessionRepo) GetInstallationCapabilities(context.Context, int64, string) ([]byte, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) GetAttachedLaunchAction(context.Context, int64, int64) (*ports.WelcomeLaunchAction, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) ListAcceptedInvitations(context.Context, int64) ([]domain.WelcomeInvitation, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) ListWelcomeOpenThreads(context.Context, int64, int64, int, map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) ListAndMarkWelcomeRequests(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeRequestItem, int, error) {
	return nil, 0, nil
}

func (r *f1StubSessionRepo) ListAndMarkWelcomeBreadcrumbs(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	return nil, 0, nil
}

func (r *f1StubSessionRepo) CountInboxPending(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}

func (r *f1StubSessionRepo) GetOwnerHuman(context.Context, int64) (domain.WelcomeAskHuman, error) {
	return domain.WelcomeAskHuman{}, nil
}

func (r *f1StubSessionRepo) GetWelcomeRepositoryInput(context.Context, int64, int64, *int64, string, string) (*domain.WelcomeRepoInput, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) ListSharedExternalThreads(context.Context, int64, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *f1StubSessionRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

// --- *stubUIRepo ---

func (s *stubUIRepo) TeamContextTagsByIDs(context.Context, []int64) (map[int64][]string, error) {
	return nil, nil
}
