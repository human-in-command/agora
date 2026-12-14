package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ProjectMachineItem carries a machine summary with its computed online status.
type ProjectMachineItem struct {
	ID     int64
	Name   string
	Kind   string
	Online bool
}

// IsSessionLiaison reports whether sessionID is registered as a liaison session on any availability.
func (s *ProjectsService) IsSessionLiaison(ctx context.Context, sessionID int64) (bool, error) {
	if sessionID <= 0 {
		return false, nil
	}
	return s.repo.IsSessionLiaison(ctx, sessionID)
}

// ListProjectActiveAgents returns active agents and open session counts for repoDisplayName.
func (s *ProjectsService) ListProjectActiveAgents(ctx context.Context, repoDisplayName string, ownerUserID int64) ([]ports.ProjectActiveAgentRow, error) {
	if repoDisplayName == "" {
		return []ports.ProjectActiveAgentRow{}, nil
	}
	return s.repo.ListProjectActiveAgents(ctx, repoDisplayName, ownerUserID)
}

// ListRepositoryMandateHistory returns all mandate grants and revocations for repositoryID.
func (s *ProjectsService) ListRepositoryMandateHistory(ctx context.Context, repositoryID, ownerUserID int64) ([]ports.RepositoryMandateHistoryRow, error) {
	if repositoryID <= 0 {
		return []ports.RepositoryMandateHistoryRow{}, nil
	}
	return s.repo.ListRepositoryMandateHistory(ctx, repositoryID, ownerUserID)
}

// ListRepositoryMergedSources returns active merged source repositories for repositoryID.
func (s *ProjectsService) ListRepositoryMergedSources(ctx context.Context, repositoryID, ownerUserID int64) ([]ports.RepositoryMergedSourceRow, error) {
	if repositoryID <= 0 {
		return []ports.RepositoryMergedSourceRow{}, nil
	}
	return s.repo.ListRepositoryMergedSources(ctx, repositoryID, ownerUserID)
}

// GetSheetVersionAuthors returns the optional author attribution fields for versionID.
func (s *ProjectsService) GetSheetVersionAuthors(ctx context.Context, versionID int64) (ports.SheetVersionAuthorsRow, error) {
	if versionID <= 0 {
		return ports.SheetVersionAuthorsRow{}, nil
	}
	return s.repo.GetSheetVersionAuthors(ctx, versionID)
}

// ListForgeAliasesByOwner returns all forge host aliases owned by ownerUserID.
func (s *ProjectsService) ListForgeAliasesByOwner(ctx context.Context, ownerUserID int64) ([]ports.ForgeAliasRow, error) {
	if ownerUserID <= 0 {
		return []ports.ForgeAliasRow{}, nil
	}
	return s.repo.ListForgeAliasesByOwner(ctx, ownerUserID)
}

// ListProjectMachines returns non-retired machines with their liveness evaluated at the current time.
func (s *ProjectsService) ListProjectMachines(ctx context.Context, platformAdmin bool, ownerUserID int64) ([]ProjectMachineItem, error) {
	rows, err := s.repo.ListProjectMachines(ctx, platformAdmin, ownerUserID)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	out := make([]ProjectMachineItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, ProjectMachineItem{
			ID:     row.ID,
			Name:   row.Name,
			Kind:   row.Kind,
			Online: domain.IsMachineOnline(row.Live, now, domain.MachineConnectorWindow, domain.MachineSessionWindow),
		})
	}
	return out, nil
}

// ListRepositoryKeysByIDs returns canonical keys indexed by repository ID.
func (s *ProjectsService) ListRepositoryKeysByIDs(ctx context.Context, repositoryIDs []int64) (map[int64]string, error) {
	if len(repositoryIDs) == 0 {
		return map[int64]string{}, nil
	}
	return s.repo.ListRepositoryKeysByIDs(ctx, repositoryIDs)
}

// ListRepositoryAlertDiffs returns raw JSON diff bytes indexed by alert ID.
func (s *ProjectsService) ListRepositoryAlertDiffs(ctx context.Context, alertIDs []int64) (map[int64][]byte, error) {
	if len(alertIDs) == 0 {
		return map[int64][]byte{}, nil
	}
	return s.repo.ListRepositoryAlertDiffs(ctx, alertIDs)
}
