package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Compile-time checks for newly embedded aggregate sub-ports on test stubs.
var (
	_ ports.ConnectorBatchRepository             = (*lot1aOrchRepo)(nil)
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

// --- *lot1aMsgRepo ---

func (r *lot1aMsgRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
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

func (r *lot1aMachineRepo) EndMachineSessions(context.Context, int64, string, time.Time) (int64, error) {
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

func (r *spawnCatalogTestMachineRepo) EndMachineSessions(context.Context, int64, string, time.Time) (int64, error) {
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

func (r *failoverStubWorkerRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) ListClientZDROwners(context.Context) ([]int64, error) {
	return nil, nil
}

func (r *failoverStubWorkerRepo) ListThreadZDRNotices(context.Context, []int64) ([]domain.ThreadZDRNotice, error) {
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

func (f *fakeStuckWorkerRepo) LoadThreadZDR(context.Context, int64, ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ListClientZDROwners(context.Context) ([]int64, error) {
	return nil, nil
}

func (f *fakeStuckWorkerRepo) ListThreadZDRNotices(context.Context, []int64) ([]domain.ThreadZDRNotice, error) {
	return nil, nil
}
