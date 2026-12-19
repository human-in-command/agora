package app

import (
	"context"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// Compile-time checks for newly embedded aggregate sub-ports on test stubs.
var (
	_ ports.ConnectorBatchRepository             = (*lot1aOrchRepo)(nil)
	_ ports.ConnectorDeliveryParityRepository    = (*lot1aOrchRepo)(nil)
	_ ports.CompactionLifecycleRepository        = (*lot1aOrchRepo)(nil)
	_ ports.LevelsPanelRepository                = (*lot1aOrchRepo)(nil)
	_ ports.PermissionWaitRepository             = (*lot1aOrchRepo)(nil)
	_ ports.PermissionRequestLifecycleRepository = (*lot1aOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*lot1aOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*lot1aMsgRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*lot1aSessionRepo)(nil)
	_ ports.AgentNewsRepository                  = (*lot1aSessionRepo)(nil)
	_ ports.WelcomeRepository                    = (*lot1aSessionRepo)(nil)
	_ ports.MachineTokenOverlapChecker           = (*lot1aMachineRepo)(nil)
	_ ports.EnrollmentApprovalRepository         = (*lot1aMachineRepo)(nil)
	_ ports.ThreadZDRNoticeRepository            = (*failoverStubWorkerRepo)(nil)
	_ ports.HandoffRepository                    = (*lot1aOrchRepo)(nil)
	_ ports.WarmHibernateHandoffRepository       = (*lot1aOrchRepo)(nil)
	_ ports.OrchestrationAuthzRepository         = (*lot1aOrchRepo)(nil)
	_ ports.LaunchApprovalRepository             = (*lot1aOrchRepo)(nil)
	_ ports.OrchestrationLevelRepository         = (*lot1aOrchRepo)(nil)
	_ ports.InstallationAccountsRepository       = (*lot1aOrchRepo)(nil)
	_ ports.ProjectMarksRepository               = (*lot1aOrchRepo)(nil)
	_ ports.SecretReceiptRepository              = (*lot1aOrchRepo)(nil)
	_ ports.HandoffRepository                    = (*stubOrchRepo)(nil)
	_ ports.ConnectorDeliveryParityRepository    = (*stubOrchRepo)(nil)
	_ ports.WarmHibernateHandoffRepository       = (*stubOrchRepo)(nil)
	_ ports.OrchestrationAuthzRepository         = (*stubOrchRepo)(nil)
	_ ports.LaunchApprovalRepository             = (*stubOrchRepo)(nil)
	_ ports.OrchestrationLevelRepository         = (*stubOrchRepo)(nil)
	_ ports.InstallationAccountsRepository       = (*stubOrchRepo)(nil)
	_ ports.ProjectMarksRepository               = (*stubOrchRepo)(nil)
	_ ports.SecretReceiptRepository              = (*stubOrchRepo)(nil)
	_ ports.PublicAgentNameResolver              = (*lot1aMsgRepo)(nil)
	_ ports.WarmHibernateWorkerRepository        = (*stubWorkerRepo)(nil)
	_ ports.CreditAntiCascadeRepository          = (*stubWorkerRepo)(nil)
	_ ports.ProjectMarksRepository               = (*stubWorkerRepo)(nil)
	_ ports.WorkerCompactionSweeper              = (*stubWorkerRepo)(nil)
	_ ports.WorkerPermissionSweeper              = (*stubWorkerRepo)(nil)
	_ ports.WarmHibernateWorkerRepository        = (*failoverStubWorkerRepo)(nil)
	_ ports.CreditAntiCascadeRepository          = (*failoverStubWorkerRepo)(nil)
	_ ports.ProjectMarksRepository               = (*failoverStubWorkerRepo)(nil)
	_ ports.WorkerCompactionSweeper              = (*failoverStubWorkerRepo)(nil)
	_ ports.WorkerPermissionSweeper              = (*failoverStubWorkerRepo)(nil)
)

// --- *lot1aOrchRepo ---

func (r *lot1aOrchRepo) GetConnectorSessionGuards(_ context.Context, sessionIDs []int64) (map[int64]ports.ConnectorSessionGuard, error) {
	var machineID int64
	if len(r.installations) > 0 {
		machineID = r.installations[0].MachineID
	}
	out := make(map[int64]ports.ConnectorSessionGuard, len(sessionIDs))
	for _, id := range sessionIDs {
		out[id] = ports.ConnectorSessionGuard{SessionID: id, MachineID: machineID}
	}
	return out, nil
}

func (r *lot1aOrchRepo) UpsertSessionMetricsBatch(ctx context.Context, recs []domain.SessionMetricRecord) error {
	for _, rec := range recs {
		if err := r.UpsertSessionMetrics(ctx, rec); err != nil {
			return err
		}
	}
	return nil
}

func (r *lot1aOrchRepo) UpsertActivityMinutesBatch(context.Context, []domain.ActivityMinuteRecord) error {
	return nil
}

func (r *lot1aOrchRepo) GetSessionContextUsed(context.Context, int64) (*int, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) CompleteOpenCompactionsForSession(context.Context, int64, int, int, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListQuotaHistorySince(context.Context, int64, time.Time) ([]domain.QuotaWindow, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListRecentLaunches(context.Context, int64, int) ([]domain.LevelsPanelLaunch, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListRecentHandoffs(context.Context, int64, int) ([]domain.LevelsPanelHandoff, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListOpenSessionModels(context.Context, int64) ([]domain.LevelsPanelSession, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) LockSessionRow(context.Context, int64) error { return nil }

func (r *lot1aOrchRepo) ListOpenPermissionWaits(context.Context, int64) ([]domain.OpenPermissionWait, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) PermissionWaitExistsForKey(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) CreatePermissionWait(context.Context, int64, string, *domain.PermissionBlock, time.Time) (int64, error) {
	return 0, nil
}

func (r *lot1aOrchRepo) SetPermissionWaitDescription(context.Context, int64, *domain.PermissionBlock) error {
	return nil
}

func (r *lot1aOrchRepo) ClosePermissionWait(context.Context, int64, string, map[string]any, time.Time) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListOpenPermissionWaitCards(context.Context, int64) ([]ports.PermissionWaitCard, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListOpenPermissionRequestsForSession(context.Context, int64) ([]domain.PermissionRequest, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) MarkPermissionRequestDelivered(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) BuildSessionThreadInventory(context.Context, int64, int64, time.Time) ([]domain.HandoffThreadInventory, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListAliveSpawnedSessions(context.Context, int64) ([]domain.HandoffLaunchedSession, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) GetSessionLastSpawnAction(context.Context, int64) (*domain.Action, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) GetSessionHandoffMetadata(context.Context, int64) (string, string, *int64, error) {
	return "", "", nil, nil
}

func (r *lot1aOrchRepo) AbandonHandoff(context.Context, int64, string, time.Time) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) SilentlyCancelPendingHandoffNotes(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}

func (r *lot1aOrchRepo) UpdateHandoffParameters(context.Context, int64, []byte) error {
	return nil
}

func (r *lot1aOrchRepo) SetHandoffEnd(context.Context, int64, string, *int64) error {
	return nil
}

func (r *lot1aOrchRepo) SetHandoffPendingEnd(context.Context, int64, time.Time) error {
	return nil
}

func (r *lot1aOrchRepo) TakePendingHandoffEnd(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) GetPendingEndHandoffBySession(context.Context, int64) (domain.Handoff, error) {
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *lot1aOrchRepo) GetHandoffReturnTimestamp(context.Context, int64) (*time.Time, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) GetSuccessorRecentReturn(context.Context, int64) (*time.Time, *time.Time, error) {
	return nil, nil, nil
}

func (r *lot1aOrchRepo) ListSilentDoneHandoffsByOwner(context.Context, int64, time.Time) ([]domain.Handoff, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) UpdateHandoffNoteAndHibernate(context.Context, int64, string, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *lot1aOrchRepo) ListHibernatedHandoffIDsForThread(context.Context, int64, *int64) ([]int64, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ClaimHibernatedHandoffForLaunch(context.Context, int64, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

// A session sleeps only while its handoff is still hibernated: ending it asks
// (#1000), so the fake answers for the handoffs it was given.
func (r *lot1aOrchRepo) HibernatedHandoffExists(_ context.Context, sessionID int64) (bool, error) {
	h, ok := r.handoffs[sessionID]
	return ok && h.State == domain.HandoffStateHibernated, nil
}

func (r *lot1aOrchRepo) AbandonHibernatedHandoff(_ context.Context, sessionID int64, reason string, now time.Time) (bool, error) {
	h, ok := r.handoffs[sessionID]
	if !ok || h.State != domain.HandoffStateHibernated {
		return false, nil
	}
	h.State, h.Reason, h.AbandonedAt = domain.HandoffStateAbandoned, reason, &now
	r.handoffs[sessionID] = h
	return true, nil
}

func (r *lot1aOrchRepo) SetHandoffLaunchAction(context.Context, int64, int64) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *lot1aOrchRepo) PostHandoffStageLines(context.Context, int64, string, []byte, time.Time) ([]domain.HandoffTransferredThread, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) GetLaunchApproval(context.Context, int64, int64, *int64) (domain.LaunchApproval, error) {
	return domain.LaunchApproval{}, nil
}

func (r *lot1aOrchRepo) ConsumeLaunchApproval(context.Context, int64, string, *int64, *int64, *int64, *int64, time.Time) (bool, error) {
	return true, nil
}

func (r *lot1aOrchRepo) ListUserLevelOverrides(context.Context, int64) ([]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListUserLevelOverridesByOwners(context.Context, []int64) (map[int64][]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListUserLevelModelChoices(context.Context, int64) ([]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListUserLevelModelChoicesByOwners(context.Context, []int64) (map[int64][]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) UpsertUserLevelOverrides(context.Context, int64, []domain.UserLevelOverride, [][3]string, time.Time) error {
	return nil
}

func (r *lot1aOrchRepo) RecordArbitrationDecision(context.Context, domain.ArbitrationAuditEntry) error {
	return nil
}

func (r *lot1aOrchRepo) UpsertInstallationAccount(context.Context, domain.InstallationAccount) error {
	return nil
}

func (r *lot1aOrchRepo) SyncInstallationAccounts(context.Context, int64, []domain.InstallationAccount) error {
	return nil
}

func (r *lot1aOrchRepo) ListInstallationAccountsByInstallationIDs(context.Context, []int64) (map[int64][]domain.InstallationAccount, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) ListOpenSessionsForArbitration(context.Context, int64) ([]domain.ArbitrationSession, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) FindAliveChainLaunch(_ context.Context, _ string, _, _ *int64, _ int64, _ string, _ time.Time) (domain.Action, bool, error) {
	if r.aliveChainLaunch != nil {
		return *r.aliveChainLaunch, true, nil
	}
	return domain.Action{}, false, nil
}

func (r *lot1aOrchRepo) UpsertToolAccount(_ context.Context, acc domain.ToolAccount) (domain.ToolAccount, error) {
	return acc, nil
}

func (r *lot1aOrchRepo) GetToolAccountByOwnerAndProvider(_ context.Context, _ int64, provider string) (domain.ToolAccount, error) {
	for _, a := range r.toolAccounts {
		if strings.EqualFold(strings.TrimSpace(a.Provider), strings.TrimSpace(provider)) {
			return a, nil
		}
	}
	return domain.ToolAccount{}, domain.ErrNotFound
}

func (r *lot1aOrchRepo) GetMachineOwnership(_ context.Context, machineID int64) (int64, bool, error) {
	return 1, false, nil
}

func (r *lot1aOrchRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *lot1aOrchRepo) UpdateDeliveryBlockageOnly(context.Context, int64, string, time.Time) error {
	return nil
}

func (r *lot1aOrchRepo) GetMaxDeliveryIDs(context.Context) (int64, int64, error) {
	return 0, 0, nil
}

func (r *lot1aOrchRepo) GetSessionSuccessorID(context.Context, int64) (*int64, error) {
	return nil, nil
}

func (r *lot1aOrchRepo) HasOtherDeliveryClaimSince(context.Context, int64, time.Time, []int64) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) MarkSecretsReceivedUpTo(context.Context, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

// --- *lot1aMsgRepo ---

func (r *lot1aMsgRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *lot1aMsgRepo) ResolvePublicAgentNames(context.Context, []int64, map[int64]int64) map[int64]domain.PublicAgentName {
	return nil
}

func (r *lot1aMsgRepo) ResolveThreadAgentIDsByRefs(context.Context, int64, []string, []string) []int64 {
	return nil
}

// --- *lot1aSessionRepo ---

func (r *lot1aSessionRepo) ClaimAgentNews(context.Context, int64, int) (int, bool, error) {
	return 0, false, nil
}

func (r *lot1aSessionRepo) GetWelcomeSessionExtras(context.Context, int64) (ports.WelcomeSessionExtras, error) {
	return ports.WelcomeSessionExtras{}, nil
}

func (r *lot1aSessionRepo) GetInstallationCapabilities(context.Context, int64, string) ([]byte, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) GetAttachedLaunchAction(context.Context, int64, int64) (*ports.WelcomeLaunchAction, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListAcceptedInvitations(context.Context, int64) ([]domain.WelcomeInvitation, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListWelcomeOpenThreads(context.Context, int64, int64, int, map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListAndMarkWelcomeRequests(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeRequestItem, int, error) {
	return nil, 0, nil
}

func (r *lot1aSessionRepo) ListAndMarkWelcomeBreadcrumbs(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	return nil, 0, nil
}

func (r *lot1aSessionRepo) CountInboxPending(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}

func (r *lot1aSessionRepo) GetOwnerHuman(context.Context, int64) (domain.WelcomeAskHuman, error) {
	return domain.WelcomeAskHuman{}, nil
}

func (r *lot1aSessionRepo) GetWelcomeRepositoryInput(context.Context, int64, int64, *int64, string, string) (*domain.WelcomeRepoInput, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) ListSharedExternalThreads(context.Context, int64, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *lot1aSessionRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

// --- *lot1aMachineRepo ---

func (r *lot1aMachineRepo) IsMachineTokenActive(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (r *lot1aMachineRepo) HasActiveMachineToken(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *lot1aMachineRepo) ApproveEnrollmentWithOptions(context.Context, int64, int64, string, bool, string, time.Time) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}

func (r *lot1aMachineRepo) EndMachineSessions(context.Context, int64, apiv3.SessionEndReason, time.Time) (int64, error) {
	return 0, nil
}

func (r *lot1aMachineRepo) LockMachineReturn(context.Context, int64) (domain.MachineReturn, error) {
	return domain.MachineReturn{}, nil
}

func (r *lot1aMachineRepo) BringMachineBack(context.Context, int64, time.Time) error {
	return nil
}

// --- *spawnCatalogTestMachineRepo ---

func (r *spawnCatalogTestMachineRepo) IsMachineTokenActive(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (r *spawnCatalogTestMachineRepo) HasActiveMachineToken(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *spawnCatalogTestMachineRepo) ApproveEnrollmentWithOptions(context.Context, int64, int64, string, bool, string, time.Time) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}

func (r *spawnCatalogTestMachineRepo) EndMachineSessions(context.Context, int64, apiv3.SessionEndReason, time.Time) (int64, error) {
	return 0, nil
}

func (r *spawnCatalogTestMachineRepo) LockMachineReturn(context.Context, int64) (domain.MachineReturn, error) {
	return domain.MachineReturn{}, nil
}

func (r *spawnCatalogTestMachineRepo) BringMachineBack(context.Context, int64, time.Time) error {
	return nil
}

// --- *stubOrchRepo ---

func (r *stubOrchRepo) GetConnectorSessionGuards(context.Context, []int64) (map[int64]ports.ConnectorSessionGuard, error) {
	return map[int64]ports.ConnectorSessionGuard{}, nil
}

func (r *stubOrchRepo) UpsertSessionMetricsBatch(context.Context, []domain.SessionMetricRecord) error {
	return nil
}

func (r *stubOrchRepo) UpsertActivityMinutesBatch(context.Context, []domain.ActivityMinuteRecord) error {
	return nil
}

func (r *stubOrchRepo) GetSessionContextUsed(context.Context, int64) (*int, error) {
	return nil, nil
}

func (r *stubOrchRepo) CompleteOpenCompactionsForSession(context.Context, int64, int, int, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListQuotaHistorySince(context.Context, int64, time.Time) ([]domain.QuotaWindow, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListRecentLaunches(context.Context, int64, int) ([]domain.LevelsPanelLaunch, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListRecentHandoffs(context.Context, int64, int) ([]domain.LevelsPanelHandoff, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListOpenSessionModels(context.Context, int64) ([]domain.LevelsPanelSession, error) {
	return nil, nil
}

func (r *stubOrchRepo) LockSessionRow(context.Context, int64) error { return nil }

func (r *stubOrchRepo) ListOpenPermissionWaits(context.Context, int64) ([]domain.OpenPermissionWait, error) {
	return nil, nil
}

func (r *stubOrchRepo) PermissionWaitExistsForKey(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) CreatePermissionWait(context.Context, int64, string, *domain.PermissionBlock, time.Time) (int64, error) {
	return 0, nil
}

func (r *stubOrchRepo) SetPermissionWaitDescription(context.Context, int64, *domain.PermissionBlock) error {
	return nil
}

func (r *stubOrchRepo) ClosePermissionWait(context.Context, int64, string, map[string]any, time.Time) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListOpenPermissionWaitCards(context.Context, int64) ([]ports.PermissionWaitCard, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListOpenPermissionRequestsForSession(context.Context, int64) ([]domain.PermissionRequest, error) {
	return nil, nil
}

func (r *stubOrchRepo) MarkPermissionRequestDelivered(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListInstallationsByMachine(context.Context, int64) ([]domain.Installation, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListInventoryChoicesByMachine(context.Context, int64) ([]domain.InventoryChoice, error) {
	return nil, nil
}

func (r *stubOrchRepo) BuildSessionThreadInventory(context.Context, int64, int64, time.Time) ([]domain.HandoffThreadInventory, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListAliveSpawnedSessions(context.Context, int64) ([]domain.HandoffLaunchedSession, error) {
	return nil, nil
}

func (r *stubOrchRepo) GetSessionLastSpawnAction(context.Context, int64) (*domain.Action, error) {
	return nil, nil
}

func (r *stubOrchRepo) GetSessionHandoffMetadata(context.Context, int64) (string, string, *int64, error) {
	return "", "", nil, nil
}

func (r *stubOrchRepo) AbandonHandoff(context.Context, int64, string, time.Time) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) SilentlyCancelPendingHandoffNotes(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}

func (r *stubOrchRepo) UpdateHandoffParameters(context.Context, int64, []byte) error {
	return nil
}

func (r *stubOrchRepo) SetHandoffEnd(context.Context, int64, string, *int64) error {
	return nil
}

func (r *stubOrchRepo) SetHandoffPendingEnd(context.Context, int64, time.Time) error {
	return nil
}

func (r *stubOrchRepo) TakePendingHandoffEnd(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) GetPendingEndHandoffBySession(context.Context, int64) (domain.Handoff, error) {
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *stubOrchRepo) GetHandoffReturnTimestamp(context.Context, int64) (*time.Time, error) {
	return nil, nil
}

func (r *stubOrchRepo) GetSuccessorRecentReturn(context.Context, int64) (*time.Time, *time.Time, error) {
	return nil, nil, nil
}

func (r *stubOrchRepo) ListSilentDoneHandoffsByOwner(context.Context, int64, time.Time) ([]domain.Handoff, error) {
	return nil, nil
}

func (r *stubOrchRepo) UpdateHandoffNoteAndHibernate(context.Context, int64, string, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *stubOrchRepo) ListHibernatedHandoffIDsForThread(context.Context, int64, *int64) ([]int64, error) {
	return nil, nil
}

func (r *stubOrchRepo) ClaimHibernatedHandoffForLaunch(context.Context, int64, time.Time) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

// Ending a session asks whether it only sleeps (#1000): the stub answers for the
// handoffs it was given, alone and for the gesture.
func (r *stubOrchRepo) HibernatedHandoffExists(_ context.Context, sessionID int64) (bool, error) {
	h, ok := r.handoffs[sessionID]
	return ok && h.State == domain.HandoffStateHibernated, nil
}

func (r *stubOrchRepo) AbandonHibernatedHandoff(_ context.Context, sessionID int64, reason string, now time.Time) (bool, error) {
	h, ok := r.handoffs[sessionID]
	if !ok || h.State != domain.HandoffStateHibernated {
		return false, nil
	}
	h.State, h.Reason, h.AbandonedAt = domain.HandoffStateAbandoned, reason, &now
	r.handoffs[sessionID] = h
	return true, nil
}

func (r *stubOrchRepo) SetHandoffLaunchAction(context.Context, int64, int64) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (r *stubOrchRepo) PostHandoffStageLines(context.Context, int64, string, []byte, time.Time) ([]domain.HandoffTransferredThread, error) {
	return nil, nil
}

func (r *stubOrchRepo) IsLiaisonSession(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) TakesPartInTeamThread(context.Context, int64) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) GetSessionLineage(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (r *stubOrchRepo) GetSessionTerminationState(context.Context, int64) (domain.SessionTerminationState, error) {
	return domain.SessionTerminationState{}, nil
}

func (r *stubOrchRepo) RemoveSessionFromOpenThreads(context.Context, int64) error {
	return nil
}

func (r *stubOrchRepo) GetLaunchApproval(context.Context, int64, int64, *int64) (domain.LaunchApproval, error) {
	return domain.LaunchApproval{}, nil
}

func (r *stubOrchRepo) ConsumeLaunchApproval(context.Context, int64, string, *int64, *int64, *int64, *int64, time.Time) (bool, error) {
	return true, nil
}

func (r *stubOrchRepo) ListUserLevelOverrides(context.Context, int64) ([]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListUserLevelOverridesByOwners(context.Context, []int64) (map[int64][]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListUserLevelModelChoices(context.Context, int64) ([]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListUserLevelModelChoicesByOwners(context.Context, []int64) (map[int64][]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *stubOrchRepo) UpsertUserLevelOverrides(context.Context, int64, []domain.UserLevelOverride, [][3]string, time.Time) error {
	return nil
}

func (r *stubOrchRepo) RecordArbitrationDecision(context.Context, domain.ArbitrationAuditEntry) error {
	return nil
}

func (r *stubOrchRepo) UpsertInstallationAccount(context.Context, domain.InstallationAccount) error {
	return nil
}

func (r *stubOrchRepo) SyncInstallationAccounts(context.Context, int64, []domain.InstallationAccount) error {
	return nil
}

func (r *stubOrchRepo) ListInstallationAccountsByInstallationIDs(context.Context, []int64) (map[int64][]domain.InstallationAccount, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListOpenSessionsForArbitration(context.Context, int64) ([]domain.ArbitrationSession, error) {
	return nil, nil
}

func (r *stubOrchRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *stubOrchRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *stubOrchRepo) UpdateDeliveryBlockageOnly(context.Context, int64, string, time.Time) error {
	return nil
}

func (r *stubOrchRepo) GetMaxDeliveryIDs(context.Context) (int64, int64, error) {
	return 0, 0, nil
}

func (r *stubOrchRepo) GetSessionSuccessorID(context.Context, int64) (*int64, error) {
	return nil, nil
}

func (r *stubOrchRepo) HasOtherDeliveryClaimSince(context.Context, int64, time.Time, []int64) (bool, error) {
	return false, nil
}

func (r *stubOrchRepo) MarkSecretsReceivedUpTo(context.Context, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

// --- *stubSessionRepo ---

func (r *stubSessionRepo) ClaimAgentNews(context.Context, int64, int) (int, bool, error) {
	return 0, false, nil
}

func (r *stubSessionRepo) GetWelcomeSessionExtras(context.Context, int64) (ports.WelcomeSessionExtras, error) {
	return ports.WelcomeSessionExtras{}, nil
}

func (r *stubSessionRepo) GetInstallationCapabilities(context.Context, int64, string) ([]byte, error) {
	return nil, nil
}

func (r *stubSessionRepo) GetAttachedLaunchAction(context.Context, int64, int64) (*ports.WelcomeLaunchAction, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListAcceptedInvitations(context.Context, int64) ([]domain.WelcomeInvitation, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListWelcomeOpenThreads(context.Context, int64, int64, int, map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListAndMarkWelcomeRequests(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeRequestItem, int, error) {
	return nil, 0, nil
}

func (r *stubSessionRepo) ListAndMarkWelcomeBreadcrumbs(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	return nil, 0, nil
}

func (r *stubSessionRepo) CountInboxPending(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}

func (r *stubSessionRepo) GetOwnerHuman(context.Context, int64) (domain.WelcomeAskHuman, error) {
	return domain.WelcomeAskHuman{}, nil
}

func (r *stubSessionRepo) GetWelcomeRepositoryInput(context.Context, int64, int64, *int64, string, string) (*domain.WelcomeRepoInput, error) {
	return nil, nil
}

func (r *stubSessionRepo) ListSharedExternalThreads(context.Context, int64, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *stubSessionRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

// --- *turnFailureSessions ---

func (r *turnFailureSessions) ClaimAgentNews(context.Context, int64, int) (int, bool, error) {
	return 0, false, nil
}

func (r *turnFailureSessions) GetWelcomeSessionExtras(context.Context, int64) (ports.WelcomeSessionExtras, error) {
	return ports.WelcomeSessionExtras{}, nil
}

func (r *turnFailureSessions) GetInstallationCapabilities(context.Context, int64, string) ([]byte, error) {
	return nil, nil
}

func (r *turnFailureSessions) GetAttachedLaunchAction(context.Context, int64, int64) (*ports.WelcomeLaunchAction, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListAcceptedInvitations(context.Context, int64) ([]domain.WelcomeInvitation, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListWelcomeOpenThreads(context.Context, int64, int64, int, map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListAndMarkWelcomeRequests(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeRequestItem, int, error) {
	return nil, 0, nil
}

func (r *turnFailureSessions) ListAndMarkWelcomeBreadcrumbs(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	return nil, 0, nil
}

func (r *turnFailureSessions) CountInboxPending(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}

func (r *turnFailureSessions) GetOwnerHuman(context.Context, int64) (domain.WelcomeAskHuman, error) {
	return domain.WelcomeAskHuman{}, nil
}

func (r *turnFailureSessions) GetWelcomeRepositoryInput(context.Context, int64, int64, *int64, string, string) (*domain.WelcomeRepoInput, error) {
	return nil, nil
}

func (r *turnFailureSessions) ListSharedExternalThreads(context.Context, int64, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *turnFailureSessions) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

// --- *sessionRefStubRepo ---

func (r *sessionRefStubRepo) ClaimAgentNews(context.Context, int64, int) (int, bool, error) {
	return 0, false, nil
}

func (r *sessionRefStubRepo) GetWelcomeSessionExtras(context.Context, int64) (ports.WelcomeSessionExtras, error) {
	return ports.WelcomeSessionExtras{}, nil
}

func (r *sessionRefStubRepo) GetInstallationCapabilities(context.Context, int64, string) ([]byte, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) GetAttachedLaunchAction(context.Context, int64, int64) (*ports.WelcomeLaunchAction, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListAcceptedInvitations(context.Context, int64) ([]domain.WelcomeInvitation, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListWelcomeOpenThreads(context.Context, int64, int64, int, map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListAndMarkWelcomeRequests(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeRequestItem, int, error) {
	return nil, 0, nil
}

func (r *sessionRefStubRepo) ListAndMarkWelcomeBreadcrumbs(context.Context, int64, int64, int, string, time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	return nil, 0, nil
}

func (r *sessionRefStubRepo) CountInboxPending(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}

func (r *sessionRefStubRepo) GetOwnerHuman(context.Context, int64) (domain.WelcomeAskHuman, error) {
	return domain.WelcomeAskHuman{}, nil
}

func (r *sessionRefStubRepo) GetWelcomeRepositoryInput(context.Context, int64, int64, *int64, string, string) (*domain.WelcomeRepoInput, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) ListSharedExternalThreads(context.Context, int64, int64, int64, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *sessionRefStubRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

// --- Worker stubs (*stubWorkerRepo, *failoverStubWorkerRepo, *lockStubWorkerRepo, *fakeStuckWorkerRepo) ---

func (r *stubWorkerRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListClientZDROwners(context.Context) ([]int64, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListThreadZDRNotices(context.Context, []int64) ([]domain.ThreadZDRNotice, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListWarmHibernateCandidates(context.Context) ([]ports.WarmHibernateCandidateRow, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListRecentCreditSwitches(context.Context, int64, time.Time) ([]domain.RecentCreditSwitch, error) {
	return nil, nil
}

func (r *stubWorkerRepo) CreditPauseNoticeAlreadyPosted(context.Context, int64, string, string) (bool, error) {
	return false, nil
}

func (r *stubWorkerRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *stubWorkerRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *stubWorkerRepo) CancelCompactionsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *stubWorkerRepo) SweepPermissionRequests(context.Context, time.Time) ([]ports.SweptPermissionRequest, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) ListClientZDROwners(context.Context) ([]int64, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) ListThreadZDRNotices(context.Context, []int64) ([]domain.ThreadZDRNotice, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) ListWarmHibernateCandidates(context.Context) ([]ports.WarmHibernateCandidateRow, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *failoverStubWorkerRepo) CancelCompactionsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) SweepPermissionRequests(context.Context, time.Time) ([]ports.SweptPermissionRequest, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) ListClientZDROwners(context.Context) ([]int64, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) ListThreadZDRNotices(context.Context, []int64) ([]domain.ThreadZDRNotice, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) ListWarmHibernateCandidates(context.Context) ([]ports.WarmHibernateCandidateRow, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) ListRecentCreditSwitches(context.Context, int64, time.Time) ([]domain.RecentCreditSwitch, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) CreditPauseNoticeAlreadyPosted(context.Context, int64, string, string) (bool, error) {
	return false, nil
}

func (r *lockStubWorkerRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (r *lockStubWorkerRepo) CancelCompactionsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (r *lockStubWorkerRepo) SweepPermissionRequests(context.Context, time.Time) ([]ports.SweptPermissionRequest, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ListClientZDROwners(context.Context) ([]int64, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ListThreadZDRNotices(context.Context, []int64) ([]domain.ThreadZDRNotice, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ListWarmHibernateCandidates(context.Context) ([]ports.WarmHibernateCandidateRow, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ListRecentCreditSwitches(context.Context, int64, time.Time) ([]domain.RecentCreditSwitch, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) CreditPauseNoticeAlreadyPosted(context.Context, int64, string, string) (bool, error) {
	return false, nil
}

func (f *fakeStuckWorkerRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{}, nil
}

func (f *fakeStuckWorkerRepo) CancelCompactionsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ClosePermissionWaitsOfEndedSessions(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) SweepPermissionRequests(context.Context, time.Time) ([]ports.SweptPermissionRequest, error) {
	return nil, nil
}
