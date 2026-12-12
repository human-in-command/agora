package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.ProjectMarksRepository = (*OrchestrationRepo)(nil)
	_ ports.ProjectMarksRepository = (*WorkerRepo)(nil)
)

// LoadMarkedProjects implements ports.ProjectMarksRepository.
func (r *OrchestrationRepo) LoadMarkedProjects(ctx context.Context, ownerUserID int64) (*domain.ProjectIndex, error) {
	return loadMarkedProjects(ctx, QuerierFromContext(ctx, r.pool), ownerUserID)
}

// LoadSessionProjectInput implements ports.ProjectMarksRepository.
func (r *OrchestrationRepo) LoadSessionProjectInput(ctx context.Context, sessionID int64) (domain.SessionProjectInput, error) {
	return loadSessionProjectInput(ctx, QuerierFromContext(ctx, r.pool), sessionID)
}

// LoadMarkedProjects implements ports.ProjectMarksRepository.
func (r *WorkerRepo) LoadMarkedProjects(ctx context.Context, ownerUserID int64) (*domain.ProjectIndex, error) {
	return loadMarkedProjects(ctx, QuerierFromContext(ctx, r.pool), ownerUserID)
}

// LoadSessionProjectInput implements ports.ProjectMarksRepository.
func (r *WorkerRepo) LoadSessionProjectInput(ctx context.Context, sessionID int64) (domain.SessionProjectInput, error) {
	return loadSessionProjectInput(ctx, QuerierFromContext(ctx, r.pool), sessionID)
}

// loadMarkedProjects loads the owner's projects to find the one a launch is for; nil when
// none of them carries a mark and no subscription is supervised. A read error is returned: a mark must never be skipped
// silently.
func loadMarkedProjects(ctx context.Context, q Querier, ownerUserID int64) (*domain.ProjectIndex, error) {
	var marked bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM repositories
		    WHERE owner_user_id = $1 AND (client_zdr OR no_supervised))
		OR EXISTS (
		    SELECT 1 FROM tool_account_choices c
		    JOIN tool_accounts ta ON ta.id = c.tool_account_id
		    WHERE ta.owner_user_id = $1 AND c.kind = 'supervised' AND c.state = 'confirmed')
	`, ownerUserID).Scan(&marked); err != nil {
		return nil, fmt.Errorf("look for marked projects of owner %d: %w", ownerUserID, err)
	}
	if !marked {
		return nil, nil
	}

	var repos []domain.ProjectIndexRepo
	if err := eachRow(ctx, q, func(rows pgx.Rows) error {
		var p domain.ProjectIndexRepo
		if err := rows.Scan(&p.ID, &p.CanonicalKey, &p.DisplayName, &p.MergedIntoID, &p.Spaces, &p.AllSpaces, &p.ClientZDR, &p.NoSupervised); err != nil {
			return err
		}
		repos = append(repos, p)
		return nil
	}, `
		SELECT r.id, r.canonical_key, r.display_name, r.merged_into_id,
		       ARRAY(SELECT s.key FROM repository_spaces rs JOIN spaces s ON s.id = rs.space_id WHERE rs.repository_id = r.id ORDER BY s.key ASC),
		       r.all_spaces, r.client_zdr, r.no_supervised
		FROM repositories r WHERE r.owner_user_id = $1 ORDER BY r.id`, ownerUserID); err != nil {
		return nil, fmt.Errorf("list projects of owner %d: %w", ownerUserID, err)
	}

	keyAliases := map[string]int64{}
	if err := eachRow(ctx, q, func(rows pgx.Rows) error {
		var key string
		var id int64
		if err := rows.Scan(&key, &id); err != nil {
			return err
		}
		keyAliases[key] = id
		return nil
	}, `SELECT alias_key, repository_id FROM repository_key_aliases WHERE owner_user_id = $1`, ownerUserID); err != nil {
		return nil, fmt.Errorf("list project key aliases of owner %d: %w", ownerUserID, err)
	}

	forge := map[string]string{}
	if err := eachRow(ctx, q, func(rows pgx.Rows) error {
		var alias, canonical string
		if err := rows.Scan(&alias, &canonical); err != nil {
			return err
		}
		forge[alias] = canonical
		return nil
	}, `SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1 ORDER BY id`, ownerUserID); err != nil {
		return nil, fmt.Errorf("list forge aliases of owner %d: %w", ownerUserID, err)
	}

	var presences []domain.ProjectIndexPresence
	if err := eachRow(ctx, q, func(rows pgx.Rows) error {
		var p domain.ProjectIndexPresence
		if err := rows.Scan(&p.RepositoryID, &p.MachineID, &p.Path); err != nil {
			return err
		}
		presences = append(presences, p)
		return nil
	}, `
		SELECT p.repository_id, p.machine_id, p.path
		FROM repository_presences p
		JOIN repositories r ON r.id = p.repository_id
		WHERE r.owner_user_id = $1 AND p.archived_at IS NULL`, ownerUserID); err != nil {
		return nil, fmt.Errorf("list project folders of owner %d: %w", ownerUserID, err)
	}
	return domain.NewProjectIndex(repos, keyAliases, forge, presences), nil
}

func eachRow(ctx context.Context, q Querier, scan func(pgx.Rows) error, sql string, args ...any) error {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func loadSessionProjectInput(ctx context.Context, q Querier, sessionID int64) (domain.SessionProjectInput, error) {
	var in domain.SessionProjectInput
	err := q.QueryRow(ctx, `
		SELECT s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''),
		       COALESCE(s.cwd, ''), COALESCE(a.repo, ''), a.machine_id
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		WHERE s.id = $1
	`, sessionID).Scan(&in.RepositoryID, &in.Remote, &in.RepoRoot, &in.CWD, &in.AgentRepo, &in.MachineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SessionProjectInput{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.SessionProjectInput{}, fmt.Errorf("read where session %d works: %w", sessionID, err)
	}
	return in, nil
}
