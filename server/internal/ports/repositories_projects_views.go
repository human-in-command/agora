package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// ProjectActiveAgentRow holds an active agent summary associated with a project repository.
type ProjectActiveAgentRow struct {
	AgentID      int64
	Name         string
	Handle       string
	Machine      string
	AgentType    string
	SessionCount int
	LastSeenAt   time.Time
}

// RepositoryMandateHistoryRow holds a single mandate history record for a repository.
type RepositoryMandateHistoryRow struct {
	ID         int64
	Scope      string
	Exceptions string
	GrantedAt  time.Time
	GrantedBy  string
	RevokedAt  *time.Time
	RevokedBy  *string
}

// RepositoryMergedSourceRow holds a merged source repository entry for a target repository.
type RepositoryMergedSourceRow struct {
	SourceRepoID int64
	MergeID      int64
	DisplayName  string
	CanonicalKey string
	MergedAt     time.Time
	MergedBy     string
}

// SheetVersionAuthorsRow holds the optional author attribution columns of a sheet version.
type SheetVersionAuthorsRow struct {
	AuthorAgentID   *int64
	AuthorSessionID *int64
	AuthorMachine   *string
}

// ForgeAliasRow holds a forge host alias owned by a user.
type ForgeAliasRow struct {
	ID            int64
	AliasHost     string
	CanonicalHost string
	CreatedAt     time.Time
	CreatedBy     string
}

// ProjectMachineRow holds a non-retired machine with its connector and session liveness timestamps.
type ProjectMachineRow struct {
	ID   int64
	Name string
	Kind string
	Live domain.MachineLiveness
}

// ProjectsViewRepository provides read queries supporting project view enrichment,
// forge aliases, project machines, and For You project alerts.
type ProjectsViewRepository interface {
	IsSessionLiaison(ctx context.Context, sessionID int64) (bool, error)
	ListProjectActiveAgents(ctx context.Context, repoDisplayName string, ownerUserID int64) ([]ProjectActiveAgentRow, error)
	ListRepositoryMandateHistory(ctx context.Context, repositoryID, ownerUserID int64) ([]RepositoryMandateHistoryRow, error)
	ListRepositoryMergedSources(ctx context.Context, repositoryID, ownerUserID int64) ([]RepositoryMergedSourceRow, error)
	GetSheetVersionAuthors(ctx context.Context, versionID int64) (SheetVersionAuthorsRow, error)
	ListForgeAliasesByOwner(ctx context.Context, ownerUserID int64) ([]ForgeAliasRow, error)
	ListProjectMachines(ctx context.Context, platformAdmin bool, ownerUserID int64) ([]ProjectMachineRow, error)
	ListRepositoryKeysByIDs(ctx context.Context, repositoryIDs []int64) (map[int64]string, error)
	ListRepositoryAlertDiffs(ctx context.Context, alertIDs []int64) (map[int64][]byte, error)
}
