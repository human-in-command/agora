package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// ThreadScopeInfo carries minimal thread metadata for sheet visibility checks.
type ThreadScopeInfo struct {
	ThreadID    int64
	Scope       string
	OwnerUserID *int64
	State       string
}

// ThreadParticipantRepoInfo carries participant metadata needed to resolve
// which owner repositories are represented in a thread.
type ThreadParticipantRepoInfo struct {
	AgentID              int64
	AgentType            string
	Repo                 string
	OwnerUserID          *int64
	SessionID            *int64
	SessionRepoID        *int64
	SessionCWD           string
	AddedByType          string
	ThreadCreatedByType  string
}

// ActiveGatewayInfo summarizes an active, non-revoked guest gateway on a thread.
type ActiveGatewayInfo struct {
	ID        int64
	CreatedBy string
}

// ProjectsRepository manages durable project directory state: repositories,
// key aliases, sheet versions, presences, alerts, reversible merges, drifts,
// thread sheet visibility, published services, and repository mandates.
type ProjectsRepository interface {
	// Repositories and key aliases.
	CreateRepository(ctx context.Context, r domain.Repository) (domain.Repository, error)
	GetRepository(ctx context.Context, id int64) (domain.Repository, error)
	GetRepositoryByCanonicalKey(ctx context.Context, ownerUserID int64, key string) (domain.Repository, bool, error)
	GetRepositoryByName(ctx context.Context, ownerUserID int64, name string) (domain.Repository, bool, error)
	ListRepositories(ctx context.Context, ownerUserID int64, includeMerged bool) ([]domain.Repository, error)
	UpdateRepositoryKeys(ctx context.Context, ownerUserID, repoID int64, canonicalKey string, aliases []string, now time.Time) error
	UpdateRepositorySheetMeta(ctx context.Context, repoID int64, version int, status string, clearMark bool, now time.Time) error
	VerifyRepository(ctx context.Context, repoID int64, verifiedBy string, now time.Time) error
	MarkRepository(ctx context.Context, repoID int64, mark, reason, by string, now time.Time) error
	ListKeyAliasesForOwner(ctx context.Context, ownerUserID int64) (map[int64][]string, error)
	ListKeyAliasesForRepo(ctx context.Context, repoID int64) ([]string, error)

	// Sheet versions.
	CreateSheetVersion(ctx context.Context, v domain.RepositorySheetVersion) (domain.RepositorySheetVersion, error)
	GetSheetVersion(ctx context.Context, repoID int64, version int) (domain.RepositorySheetVersion, error)
	ListSheetVersions(ctx context.Context, repoID int64) ([]domain.RepositorySheetVersion, error)
	ListLatestSheetVersionsForOwner(ctx context.Context, ownerUserID int64) (map[int64]domain.RepositorySheetVersion, error)

	// Presences, machines, ZDR choices, and agent activity.
	UpsertPresence(ctx context.Context, p domain.RepositoryPresence) (domain.RepositoryPresence, error)
	UpsertMeasuredPresence(ctx context.Context, repoID, machineID int64, path string, measured domain.MeasuredPresence, measuredAt time.Time, measuredBy string, now time.Time) (domain.RepositoryPresence, error)
	ListPresencesForRepo(ctx context.Context, repoID int64) ([]domain.RepositoryPresence, error)
	ListPresencesForOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.RepositoryPresence, error)
	FindMachineByName(ctx context.Context, ownerUserID int64, name string) (domain.Machine, error)
	ListOwnerMachines(ctx context.Context, ownerUserID int64) ([]domain.Machine, error)
	ListZDRChoicesForOwner(ctx context.Context, ownerUserID int64) (map[int64]map[string]string, error)
	ListOwnerAgentActivity(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.AgentActivityRow, error)
	GetSessionCWD(ctx context.Context, sessionID int64) (string, error)

	// Review alerts.
	CreateAlert(ctx context.Context, a domain.RepositoryAlert) (domain.RepositoryAlert, error)
	GetAlert(ctx context.Context, alertID int64) (domain.RepositoryAlert, error)
	ListOpenAlertsForRepo(ctx context.Context, repoID int64) ([]domain.RepositoryAlert, error)
	ListOpenAlertsForOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.RepositoryAlert, error)
	ResolveAlert(ctx context.Context, alertID int64, resolvedBy, resolution string, now time.Time) (domain.RepositoryAlert, error)

	// Reversible merges.
	MergeRepositories(ctx context.Context, ownerUserID, targetID, sourceID int64, mergedBy string, now time.Time) (domain.RepositoryMerge, error)
	UnmergeRepository(ctx context.Context, ownerUserID, sourceID int64, revertedBy string, now time.Time) (domain.RepositoryMerge, error)

	// Collector drifts.
	UpsertDrift(ctx context.Context, d domain.RepositoryDrift) (domain.RepositoryDrift, error)
	ListOpenDriftsForRepo(ctx context.Context, repoID int64) ([]domain.RepositoryDrift, error)
	ListOpenDriftsForOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.RepositoryDrift, error)
	ResolveOpenDriftsForRepo(ctx context.Context, repoID int64, resolvedBy, resolution string, now time.Time) (int, error)

	// Isolation, confidentiality notice, and thread sheet visibility.
	IsLiaisonSession(ctx context.Context, sessionID int64) (bool, error)
	SessionHasExternalThread(ctx context.Context, agentID, sessionID, ownerUserID int64, now time.Time) (bool, error)
	GetThreadScope(ctx context.Context, threadID int64) (ThreadScopeInfo, error)
	ListThreadParticipantInfo(ctx context.Context, threadID int64) ([]ThreadParticipantRepoInfo, error)
	ListActiveGatewaysForThread(ctx context.Context, threadID int64, now time.Time) ([]ActiveGatewayInfo, error)
	ListThreadSheetVisibility(ctx context.Context, threadID int64) (map[int64]domain.ThreadSheetVisibility, error)
	UpsertThreadSheetVisibility(ctx context.Context, v domain.ThreadSheetVisibility) (domain.ThreadSheetVisibility, error)

	// Published services.
	CreatePublishedService(ctx context.Context, s domain.PublishedService) (domain.PublishedService, error)
	GetPublishedService(ctx context.Context, serviceID int64) (domain.PublishedService, error)
	ListPublishedServices(ctx context.Context, ownerUserID int64, repoID *int64, state string) ([]domain.PublishedService, error)
	UpdatePublishedServiceState(ctx context.Context, s domain.PublishedService) (domain.PublishedService, error)
	UpdatePublishedServiceExposure(ctx context.Context, serviceID int64, exp domain.ServiceExposure, measuredAt time.Time, measuredBy string, audit *domain.ServiceExposureAudit, now time.Time) (domain.PublishedService, error)

	// Repository mandates.
	SetRepositoryMandate(ctx context.Context, m domain.RepositoryMandate) (domain.RepositoryMandate, error)
	RevokeRepositoryMandate(ctx context.Context, repoID int64, revokedBy string, now time.Time) (domain.RepositoryMandate, bool, error)
	GetActiveMandateForRepo(ctx context.Context, repoID int64) (*domain.RepositoryMandate, error)
	ListActiveMandatesForOwner(ctx context.Context, ownerUserID int64) (map[int64]domain.RepositoryMandate, error)
}
