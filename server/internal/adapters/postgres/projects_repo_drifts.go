package postgres

// ProjectsRepo drifts: drift upserts and resolution, liaison checks and thread
// participant scope.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"time"
)

func scanDrift(row pgx.Row) (domain.RepositoryDrift, error) {
	var (
		d          domain.RepositoryDrift
		detailsRaw []byte
		resolvedBy *string
		resolution *string
	)
	err := row.Scan(
		&d.ID, &d.OwnerUserID, &d.RepositoryID, &d.MachineID, &d.MachineName,
		&d.Fingerprint, &d.Kind, &d.Subject, &d.Summary, &detailsRaw,
		&d.DetectedAt, &d.CreatedAt, &d.ResolvedAt, &resolvedBy, &resolution,
	)
	if err != nil {
		return domain.RepositoryDrift{}, err
	}
	d.ResolvedBy = derefText(resolvedBy)
	d.Resolution = derefText(resolution)
	if len(detailsRaw) > 0 {
		_ = json.Unmarshal(detailsRaw, &d.Details)
	}
	if d.Details == nil {
		d.Details = map[string]any{}
	}
	return d, nil
}

func (r *ProjectsRepo) UpsertDrift(ctx context.Context, d domain.RepositoryDrift) (domain.RepositoryDrift, error) {
	out, _, err := r.InsertDriftIfNew(ctx, d)
	return out, err
}

const driftReturnCols = `id, owner_user_id, repository_id, machine_id,
	(SELECT name FROM machines WHERE id = repository_drifts.machine_id),
	fingerprint, kind, subject, summary, details,
	detected_at, created_at, resolved_at, resolved_by, resolution`

func (r *ProjectsRepo) InsertDriftIfNew(ctx context.Context, d domain.RepositoryDrift) (domain.RepositoryDrift, bool, error) {
	detJSON, _ := json.Marshal(d.Details)
	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_drifts (
			owner_user_id, repository_id, machine_id, fingerprint, kind,
			subject, summary, details, detected_at, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (repository_id, machine_id, fingerprint) DO NOTHING
		RETURNING `+driftReturnCols,
		d.OwnerUserID, d.RepositoryID, d.MachineID, d.Fingerprint, d.Kind,
		d.Subject, d.Summary, detJSON, d.DetectedAt.UTC(), d.CreatedAt.UTC(),
	)
	out, err := scanDrift(row)
	if err == nil {
		return out, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.RepositoryDrift{}, false, err
	}
	existing, err := scanDrift(r.q(ctx).QueryRow(ctx, `
		SELECT `+driftReturnCols+` FROM repository_drifts
		WHERE repository_id = $1 AND machine_id = $2 AND fingerprint = $3`,
		d.RepositoryID, d.MachineID, d.Fingerprint))
	if err != nil {
		return domain.RepositoryDrift{}, false, err
	}
	return existing, false, nil
}

func (r *ProjectsRepo) ListOpenDriftsForRepo(ctx context.Context, repoID int64) ([]domain.RepositoryDrift, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT d.id, d.owner_user_id, d.repository_id, d.machine_id, m.name,
		       d.fingerprint, d.kind, d.subject, d.summary, d.details,
		       d.detected_at, d.created_at, d.resolved_at, d.resolved_by, d.resolution
		FROM repository_drifts d
		JOIN machines m ON m.id = d.machine_id
		WHERE d.repository_id = $1 AND d.resolved_at IS NULL
		ORDER BY d.detected_at DESC`,
		repoID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RepositoryDrift
	for rows.Next() {
		d, err := scanDrift(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListOpenDriftsForOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.RepositoryDrift, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT d.id, d.owner_user_id, d.repository_id, d.machine_id, m.name,
		       d.fingerprint, d.kind, d.subject, d.summary, d.details,
		       d.detected_at, d.created_at, d.resolved_at, d.resolved_by, d.resolution
		FROM repository_drifts d
		JOIN machines m ON m.id = d.machine_id
		WHERE d.owner_user_id = $1 AND d.resolved_at IS NULL
		ORDER BY d.detected_at DESC`,
		ownerUserID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]domain.RepositoryDrift)
	for rows.Next() {
		d, err := scanDrift(rows)
		if err != nil {
			return nil, err
		}
		out[d.RepositoryID] = append(out[d.RepositoryID], d)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ResolveOpenDriftsForRepo(ctx context.Context, repoID int64, resolvedBy, resolution string, now time.Time) (int, error) {
	tag, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_drifts
		SET resolved_at = $1, resolved_by = $2, resolution = $3
		WHERE repository_id = $4 AND resolved_at IS NULL`,
		now.UTC(), resolvedBy, resolution, repoID,
	)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// -- Isolation, confidentiality notice & thread sheet visibility -------------

func (r *ProjectsRepo) IsLiaisonSession(ctx context.Context, sessionID int64) (bool, error) {
	var exists bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM availabilities
			WHERE liaison_session_id = $1
		)`,
		sessionID,
	).Scan(&exists)
	return exists, err
}

func (r *ProjectsRepo) SessionHasExternalThread(ctx context.Context, agentID, sessionID, ownerUserID int64, now time.Time) (bool, error) {
	var exists bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM threads t
			JOIN thread_participants tp
			  ON tp.thread_id = t.id
			 AND tp.agent_id = $1
			 AND (tp.session_id IS NULL OR tp.session_id = $2)
			WHERE t.state = 'open'
			  AND t.archived_at IS NULL
			  AND (
				t.scope = 'team'
				OR t.team_id IS NOT NULL
				OR ($3 > 0 AND t.owner_user_id IS NOT NULL AND t.owner_user_id <> $3)
				OR EXISTS (
					SELECT 1 FROM gateways g
					WHERE g.thread_id = t.id
					  AND g.revoked_at IS NULL
					  AND g.expires_at > $4
				)
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp2
					JOIN agents a2 ON a2.id = tp2.agent_id
					JOIN machines m2 ON m2.id = a2.machine_id
					WHERE tp2.thread_id = t.id
					  AND (
						a2.agent_type IN ('invite', 'guest')
						OR ($3 > 0 AND COALESCE(a2.user_id, m2.owner_user_id) IS NOT NULL
						    AND COALESCE(a2.user_id, m2.owner_user_id) <> $3)
					  )
				)
			  )
		)`,
		agentID, sessionID, ownerUserID, now.UTC(),
	).Scan(&exists)
	return exists, err
}

func (r *ProjectsRepo) GetThreadScope(ctx context.Context, threadID int64) (ports.ThreadScopeInfo, error) {
	var info ports.ThreadScopeInfo
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, scope, owner_user_id, state FROM threads WHERE id = $1`,
		threadID,
	).Scan(&info.ThreadID, &info.Scope, &info.OwnerUserID, &info.State)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.ThreadScopeInfo{}, domain.ErrNotFound
		}
		return ports.ThreadScopeInfo{}, err
	}
	return info, nil
}

func (r *ProjectsRepo) ListThreadParticipantInfo(ctx context.Context, threadID int64) ([]ports.ThreadParticipantRepoInfo, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT tp.agent_id, a.agent_type, a.repo, m.owner_user_id,
		       tp.session_id, s.repository_id, COALESCE(s.cwd, ''),
		       COALESCE(ab.agent_type, ''), COALESCE(cb.agent_type, ''),
		       a.machine_id, COALESCE(s.repo_root, ''), COALESCE(s.repo_remote, '')
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = tp.session_id
		LEFT JOIN agents ab ON ab.id = tp.added_by
		LEFT JOIN agents cb ON cb.id = t.created_by
		WHERE tp.thread_id = $1
		ORDER BY tp.id`,
		threadID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ports.ThreadParticipantRepoInfo
	for rows.Next() {
		var p ports.ThreadParticipantRepoInfo
		if err := rows.Scan(
			&p.AgentID, &p.AgentType, &p.Repo, &p.OwnerUserID,
			&p.SessionID, &p.SessionRepoID, &p.SessionCWD,
			&p.AddedByType, &p.ThreadCreatedByType,
			&p.MachineID, &p.SessionRepoRoot, &p.SessionRepoRemote,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListActiveGatewaysForThread(ctx context.Context, threadID int64, now time.Time) ([]ports.ActiveGatewayInfo, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT id, created_by FROM gateways
		WHERE thread_id = $1 AND revoked_at IS NULL AND expires_at > $2`,
		threadID, now.UTC(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ports.ActiveGatewayInfo
	for rows.Next() {
		var g ports.ActiveGatewayInfo
		if err := rows.Scan(&g.ID, &g.CreatedBy); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
