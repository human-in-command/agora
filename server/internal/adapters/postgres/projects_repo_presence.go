package postgres

// ProjectsRepo presence: repository presence upserts and reads, machine and agent
// activity, and session repo context.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func scanRepoPresence(row pgx.Row) (domain.RepositoryPresence, error) {
	var (
		p          domain.RepositoryPresence
		measRaw    []byte
		measuredBy *string
	)
	err := row.Scan(
		&p.ID, &p.RepositoryID, &p.MachineID, &p.MachineName,
		&p.Path, &p.Role, &p.ArchivedAt, &p.UpdatedAt, &p.UpdatedBy,
		&measRaw, &p.MeasuredAt, &measuredBy,
	)
	if err != nil {
		return domain.RepositoryPresence{}, err
	}
	p.MeasuredBy = derefText(measuredBy)
	if len(measRaw) > 0 {
		_ = json.Unmarshal(measRaw, &p.Measured)
	}
	return p, nil
}

func (r *ProjectsRepo) UpsertPresence(ctx context.Context, p domain.RepositoryPresence) (domain.RepositoryPresence, error) {
	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_presences (repository_id, machine_id, path, role, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (repository_id, machine_id) DO UPDATE
		SET path = EXCLUDED.path,
		    role = CASE WHEN EXCLUDED.role <> '' THEN EXCLUDED.role ELSE repository_presences.role END,
		    archived_at = NULL,
		    updated_at = EXCLUDED.updated_at,
		    updated_by = EXCLUDED.updated_by
		RETURNING id, repository_id, machine_id,
		          (SELECT name FROM machines WHERE id = repository_presences.machine_id),
		          path, role, archived_at, updated_at, updated_by, measured, measured_at, measured_by`,
		p.RepositoryID, p.MachineID, p.Path, p.Role, p.UpdatedAt.UTC(), p.UpdatedBy,
	)
	return scanRepoPresence(row)
}

func (r *ProjectsRepo) UpsertMeasuredPresence(
	ctx context.Context,
	repoID, machineID int64,
	path string,
	measured domain.MeasuredPresence,
	measuredAt time.Time,
	measuredBy string,
	now time.Time,
) (domain.RepositoryPresence, error) {
	measJSON, _ := json.Marshal(measured)
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		cleanPath = "/"
	}
	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_presences (
			repository_id, machine_id, path, role, updated_at, updated_by, measured, measured_at, measured_by
		) VALUES ($1, $2, $3, '', $4, $5, $6, $7, $8)
		ON CONFLICT (repository_id, machine_id) DO UPDATE
		SET path = CASE WHEN $9 <> '' THEN $9 ELSE repository_presences.path END,
		    measured = EXCLUDED.measured,
		    measured_at = EXCLUDED.measured_at,
		    measured_by = EXCLUDED.measured_by,
		    updated_at = EXCLUDED.updated_at
		RETURNING id, repository_id, machine_id,
		          (SELECT name FROM machines WHERE id = repository_presences.machine_id),
		          path, role, archived_at, updated_at, updated_by, measured, measured_at, measured_by`,
		repoID, machineID, cleanPath, now.UTC(), measuredBy, measJSON, measuredAt.UTC(), measuredBy, strings.TrimSpace(path),
	)
	return scanRepoPresence(row)
}

func (r *ProjectsRepo) ListPresencesForRepo(ctx context.Context, repoID int64) ([]domain.RepositoryPresence, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT p.id, p.repository_id, p.machine_id, m.name, p.path, p.role,
		       p.archived_at, p.updated_at, p.updated_by, p.measured, p.measured_at, p.measured_by
		FROM repository_presences p
		JOIN machines m ON m.id = p.machine_id
		WHERE p.repository_id = $1
		ORDER BY lower(m.name)`,
		repoID,
	)
	if err != nil {
		return nil, fmt.Errorf("list presences for repo: %w", err)
	}
	defer rows.Close()
	var out []domain.RepositoryPresence
	for rows.Next() {
		p, err := scanRepoPresence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListPresencesForOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.RepositoryPresence, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT p.id, p.repository_id, p.machine_id, m.name, p.path, p.role,
		       p.archived_at, p.updated_at, p.updated_by, p.measured, p.measured_at, p.measured_by
		FROM repository_presences p
		JOIN repositories r ON r.id = p.repository_id
		JOIN machines m ON m.id = p.machine_id
		WHERE r.owner_user_id = $1
		ORDER BY p.repository_id, lower(m.name)`,
		ownerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("list presences for owner: %w", err)
	}
	defer rows.Close()
	out := make(map[int64][]domain.RepositoryPresence)
	for rows.Next() {
		p, err := scanRepoPresence(rows)
		if err != nil {
			return nil, err
		}
		out[p.RepositoryID] = append(out[p.RepositoryID], p)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) FindMachineByName(ctx context.Context, ownerUserID int64, name string) (domain.Machine, error) {
	var m domain.Machine
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, owner_user_id, name, kind, is_operator, is_interface, created_at, retired_at
		FROM machines
		WHERE owner_user_id = $1 AND lower(name) = lower($2)
		LIMIT 1`,
		ownerUserID, strings.TrimSpace(name),
	).Scan(&m.ID, &m.OwnerUserID, &m.Name, &m.Kind, &m.IsOperator, &m.IsInterface, &m.CreatedAt, &m.RetiredAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Machine{}, domain.ErrNotFound
		}
		return domain.Machine{}, fmt.Errorf("find machine by name: %w", err)
	}
	return m, nil
}

func (r *ProjectsRepo) ListOwnerMachines(ctx context.Context, ownerUserID int64) ([]domain.Machine, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT id, owner_user_id, name, kind, is_operator, is_interface, created_at, retired_at
		FROM machines
		WHERE owner_user_id = $1 AND retired_at IS NULL
		ORDER BY lower(name)`,
		ownerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("list owner machines: %w", err)
	}
	defer rows.Close()
	var out []domain.Machine
	for rows.Next() {
		var m domain.Machine
		if err := rows.Scan(&m.ID, &m.OwnerUserID, &m.Name, &m.Kind, &m.IsOperator, &m.IsInterface, &m.CreatedAt, &m.RetiredAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListOwnerAgentActivity(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.AgentActivityRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT a.id, a.name, m.name, a.agent_type, a.repo,
		       COUNT(s.id) FILTER (WHERE s.last_seen_at >= $2) AS recent_count,
		       COUNT(s.id) FILTER (WHERE s.ended_at IS NULL) AS open_count,
		       COALESCE(MAX(s.last_seen_at), a.last_seen_at) AS last_seen,
		       COALESCE(ARRAY_AGG(DISTINCT s.cwd) FILTER (WHERE s.cwd IS NOT NULL AND s.cwd <> ''), ARRAY[]::text[]) AS cwds
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.agent_id = a.id
		WHERE m.owner_user_id = $1
		GROUP BY a.id, a.name, m.name, a.agent_type, a.repo, a.last_seen_at`,
		ownerUserID, since.UTC(),
	)
	if err != nil {
		return nil, fmt.Errorf("list owner agent activity: %w", err)
	}
	defer rows.Close()
	var out []domain.AgentActivityRow
	for rows.Next() {
		var row domain.AgentActivityRow
		if err := rows.Scan(
			&row.AgentID, &row.Name, &row.Machine, &row.AgentType, &row.Repo,
			&row.SessionCount, &row.OpenSessionCount, &row.LastSeenAt, &row.SessionCWDs,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) GetSessionCWD(ctx context.Context, sessionID int64) (string, error) {
	var cwd *string
	err := r.q(ctx).QueryRow(ctx, `SELECT cwd FROM sessions WHERE id = $1`, sessionID).Scan(&cwd)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return derefText(cwd), nil
}

func (r *ProjectsRepo) GetSessionRepoContext(ctx context.Context, sessionID int64) (ports.SessionRepoContext, error) {
	var cwd, root *string
	var out ports.SessionRepoContext
	err := r.q(ctx).QueryRow(ctx, `SELECT cwd, repo_root, repository_id FROM sessions WHERE id = $1`, sessionID).
		Scan(&cwd, &root, &out.RepositoryID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.SessionRepoContext{}, nil
		}
		return ports.SessionRepoContext{}, err
	}
	out.CWD, out.RepoRoot = derefText(cwd), derefText(root)
	return out, nil
}

// -- Review alerts -----------------------------------------------------------

func (r *ProjectsRepo) GetRepositoryByPresencePath(ctx context.Context, ownerUserID, machineID int64, path string) (domain.Repository, bool, error) {
	clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
	if clean == "" {
		return domain.Repository{}, false, nil
	}
	rows, err := r.q(ctx).Query(ctx, `
		SELECT p.repository_id, p.path
		FROM repository_presences p
		JOIN repositories rep ON rep.id = p.repository_id
		WHERE rep.owner_user_id = $1 AND rep.merged_into_id IS NULL
		  AND p.machine_id = $2 AND p.archived_at IS NULL`, ownerUserID, machineID)
	if err != nil {
		return domain.Repository{}, false, err
	}
	cleanLow := strings.ToLower(clean)
	bestID, bestLen := int64(0), -1
	for rows.Next() {
		var id int64
		var pp string
		if err := rows.Scan(&id, &pp); err != nil {
			rows.Close()
			return domain.Repository{}, false, err
		}
		pp = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(pp), "\\", "/"), "/")
		if pp == "" {
			continue
		}
		ppLow := strings.ToLower(pp)
		if (cleanLow == ppLow || strings.HasPrefix(cleanLow, ppLow+"/")) && len(pp) > bestLen {
			bestID, bestLen = id, len(pp)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return domain.Repository{}, false, err
	}
	if bestID == 0 {
		return domain.Repository{}, false, nil
	}
	repo, err := r.GetRepository(ctx, bestID)
	if err != nil {
		return domain.Repository{}, false, err
	}
	return repo, true, nil
}

func (r *ProjectsRepo) ListOwnerMachineLiveness(ctx context.Context, ownerUserID int64) (map[int64]domain.MachineLiveness, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT m.id,
		       (SELECT MAX(i.measured_at) FROM installations i WHERE i.machine_id = m.id),
		       (SELECT MAX(s.last_seen_at) FROM sessions s JOIN agents a ON a.id = s.agent_id
		        WHERE a.machine_id = m.id AND s.ended_at IS NULL)
		FROM machines m WHERE m.owner_user_id = $1 AND m.kind = 'machine'`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]domain.MachineLiveness{}
	for rows.Next() {
		var id int64
		var l domain.MachineLiveness
		if err := rows.Scan(&id, &l.ConnectorSeenAt, &l.SessionSeenAt); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListOwnerAgentThreads(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.AgentThreadRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT DISTINCT tp.agent_id, t.id, t.state, t.last_activity_at
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1
		  AND a.agent_type NOT IN ('humain', 'human', 'application')
		  AND (t.state = 'open' OR t.last_activity_at >= $2)`, ownerUserID, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AgentThreadRow{}
	for rows.Next() {
		var t domain.AgentThreadRow
		if err := rows.Scan(&t.AgentID, &t.ThreadID, &t.State, &t.LastActivityAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
