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
	_ ports.CompactionLifecycleRepository        = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.LevelsPanelRepository                = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.PermissionWaitRepository             = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.PermissionRequestLifecycleRepository = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*handoffHTTPStubOrchRepo)(nil)
	_ ports.ConnectorBatchRepository             = (*f1StubOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*f1StubOrchRepo)(nil)
	_ ports.ThreadZDRRepository                  = (*f1StubSessionRepo)(nil)
	_ ports.TeamContextRepository                = (*stubUIRepo)(nil)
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
