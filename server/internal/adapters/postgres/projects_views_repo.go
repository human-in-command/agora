package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/ports"
)

var _ ports.ProjectsViewRepository = (*ProjectsRepo)(nil)

// IsSessionLiaison reports whether sessionID is registered as a liaison session on any availability.
func (r *ProjectsRepo) IsSessionLiaison(ctx context.Context, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var isLiaison bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM availabilities WHERE liaison_session_id = $1)
	`, sessionID).Scan(&isLiaison); err != nil {
		return false, fmt.Errorf("check liaison session %d: %w", sessionID, err)
	}
	return isLiaison, nil
}

// ListProjectActiveAgents returns active agents and open session counts for a repository display name.
func (r *ProjectsRepo) ListProjectActiveAgents(ctx context.Context, repoDisplayName string, ownerUserID int64) ([]ports.ProjectActiveAgentRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, a.name,
		       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
		       m.name, a.agent_type,
		       COUNT(s.id) FILTER (WHERE s.ended_at IS NULL),
		       a.last_seen_at
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.agent_id = a.id
		WHERE lower(a.repo) = lower($1) AND m.owner_user_id = $2 AND m.retired_at IS NULL
		GROUP BY a.id, a.name, m.name, a.agent_type, a.last_seen_at
		ORDER BY a.id ASC
	`, repoDisplayName, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list project active agents: %w", err)
	}
	defer rows.Close()

	out := make([]ports.ProjectActiveAgentRow, 0)
	for rows.Next() {
		var row ports.ProjectActiveAgentRow
		if err := rows.Scan(
			&row.AgentID, &row.Name, &row.Handle, &row.Machine,
			&row.AgentType, &row.SessionCount, &row.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan project active agent: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project active agents: %w", err)
	}
	return out, nil
}

// ListRepositoryMandateHistory returns all mandate grants and revocations for repositoryID.
func (r *ProjectsRepo) ListRepositoryMandateHistory(ctx context.Context, repositoryID, ownerUserID int64) ([]ports.RepositoryMandateHistoryRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, scope, exceptions, granted_at, granted_by, revoked_at, revoked_by
		FROM repository_mandates
		WHERE repository_id = $1 AND owner_user_id = $2
		ORDER BY granted_at DESC, id DESC
	`, repositoryID, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list repository mandate history: %w", err)
	}
	defer rows.Close()

	out := make([]ports.RepositoryMandateHistoryRow, 0)
	for rows.Next() {
		var row ports.RepositoryMandateHistoryRow
		if err := rows.Scan(
			&row.ID, &row.Scope, &row.Exceptions, &row.GrantedAt,
			&row.GrantedBy, &row.RevokedAt, &row.RevokedBy,
		); err != nil {
			return nil, fmt.Errorf("scan repository mandate history: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository mandate history: %w", err)
	}
	return out, nil
}

// ListRepositoryMergedSources returns active (non-reverted) merged source repositories for repositoryID.
func (r *ProjectsRepo) ListRepositoryMergedSources(ctx context.Context, repositoryID, ownerUserID int64) ([]ports.RepositoryMergedSourceRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT src.id, rm.id, src.display_name, src.canonical_key, rm.merged_at, rm.merged_by
		FROM repository_merges rm
		JOIN repositories src ON src.id = rm.source_repository_id
		WHERE rm.target_repository_id = $1
		  AND rm.owner_user_id = $2
		  AND rm.reverted_at IS NULL
		ORDER BY rm.merged_at DESC, rm.id DESC
	`, repositoryID, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list repository merged sources: %w", err)
	}
	defer rows.Close()

	out := make([]ports.RepositoryMergedSourceRow, 0)
	for rows.Next() {
		var row ports.RepositoryMergedSourceRow
		if err := rows.Scan(
			&row.SourceRepoID, &row.MergeID, &row.DisplayName,
			&row.CanonicalKey, &row.MergedAt, &row.MergedBy,
		); err != nil {
			return nil, fmt.Errorf("scan repository merged source: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository merged sources: %w", err)
	}
	return out, nil
}

// GetSheetVersionAuthors returns the author attribution fields for a sheet version, or empty if absent.
func (r *ProjectsRepo) GetSheetVersionAuthors(ctx context.Context, versionID int64) (ports.SheetVersionAuthorsRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	var row ports.SheetVersionAuthorsRow
	err := q.QueryRow(ctx, `
		SELECT author_agent_id, author_session_id, author_machine
		FROM repository_sheet_versions
		WHERE id = $1
	`, versionID).Scan(&row.AuthorAgentID, &row.AuthorSessionID, &row.AuthorMachine)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.SheetVersionAuthorsRow{}, nil
		}
		return ports.SheetVersionAuthorsRow{}, fmt.Errorf("query sheet version %d authors: %w", versionID, err)
	}
	return row, nil
}

// ListForgeAliasesByOwner returns all forge host aliases owned by ownerUserID.
func (r *ProjectsRepo) ListForgeAliasesByOwner(ctx context.Context, ownerUserID int64) ([]ports.ForgeAliasRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, alias_host, canonical_host, created_at, created_by
		FROM forge_aliases
		WHERE owner_user_id = $1
		ORDER BY canonical_host ASC, alias_host ASC, id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list forge aliases: %w", err)
	}
	defer rows.Close()

	out := make([]ports.ForgeAliasRow, 0)
	for rows.Next() {
		var row ports.ForgeAliasRow
		if err := rows.Scan(
			&row.ID, &row.AliasHost, &row.CanonicalHost,
			&row.CreatedAt, &row.CreatedBy,
		); err != nil {
			return nil, fmt.Errorf("scan forge alias: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate forge aliases: %w", err)
	}
	return out, nil
}

// ListProjectMachines returns non-retired machines with their connector and session liveness timestamps.
func (r *ProjectsRepo) ListProjectMachines(ctx context.Context, platformAdmin bool, ownerUserID int64) ([]ports.ProjectMachineRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, name, kind,
		       (SELECT MAX(i.measured_at) FROM installations i WHERE i.machine_id = machines.id),
		       (SELECT MAX(s.last_seen_at) FROM sessions s JOIN agents a ON a.id = s.agent_id
		        WHERE a.machine_id = machines.id AND s.ended_at IS NULL)
		FROM machines
		WHERE retired_at IS NULL AND kind = 'machine'
		  AND ($1::boolean OR owner_user_id = $2)
		ORDER BY id ASC
	`, platformAdmin, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list project machines: %w", err)
	}
	defer rows.Close()

	out := make([]ports.ProjectMachineRow, 0)
	for rows.Next() {
		var row ports.ProjectMachineRow
		if err := rows.Scan(
			&row.ID, &row.Name, &row.Kind,
			&row.Live.ConnectorSeenAt, &row.Live.SessionSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan project machine: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project machines: %w", err)
	}
	return out, nil
}

// ListRepositoryKeysByIDs returns canonical keys indexed by repository ID.
func (r *ProjectsRepo) ListRepositoryKeysByIDs(ctx context.Context, repositoryIDs []int64) (map[int64]string, error) {
	if len(repositoryIDs) == 0 {
		return map[int64]string{}, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, canonical_key FROM repositories WHERE id = ANY($1::bigint[])
	`, repositoryIDs)
	if err != nil {
		return nil, fmt.Errorf("list repository keys by ids: %w", err)
	}
	defer rows.Close()

	out := make(map[int64]string, len(repositoryIDs))
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, fmt.Errorf("scan repository key: %w", err)
		}
		out[id] = key
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository keys: %w", err)
	}
	return out, nil
}

// ListRepositoryAlertDiffs returns raw JSON diff bytes indexed by alert ID.
func (r *ProjectsRepo) ListRepositoryAlertDiffs(ctx context.Context, alertIDs []int64) (map[int64][]byte, error) {
	if len(alertIDs) == 0 {
		return map[int64][]byte{}, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, diff FROM repository_alerts WHERE id = ANY($1::bigint[])
	`, alertIDs)
	if err != nil {
		return nil, fmt.Errorf("list repository alert diffs: %w", err)
	}
	defer rows.Close()

	out := make(map[int64][]byte, len(alertIDs))
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("scan repository alert diff: %w", err)
		}
		out[id] = raw
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository alert diffs: %w", err)
	}
	return out, nil
}
