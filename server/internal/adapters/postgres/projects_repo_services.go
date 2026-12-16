package postgres

// ProjectsRepo services: published services, mandates, audiences and forge aliases.

import (
	"agora/server/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strconv"
	"strings"
	"time"
)

func scanService(row pgx.Row) (domain.PublishedService, error) {
	var (
		s                         domain.PublishedService
		expRaw, auditRaw          []byte
		expBy, pubBy, withdrawnBy *string
	)
	err := row.Scan(
		&s.ID, &s.OwnerUserID, &s.RepositoryID, &s.RepositoryDisplayName,
		&s.PublicName, &s.Description, &s.AudienceKind, &s.AudienceTarget, &s.State,
		&expRaw, &s.ExposureMeasuredAt, &expBy, &auditRaw,
		&s.CreatedAt, &s.CreatedBy, &s.UpdatedAt,
		&s.PublishedAt, &pubBy, &s.WithdrawnAt, &withdrawnBy,
	)
	if err != nil {
		return domain.PublishedService{}, err
	}
	s.ExposureMeasuredBy = derefText(expBy)
	s.PublishedBy = derefText(pubBy)
	s.WithdrawnBy = derefText(withdrawnBy)
	if len(expRaw) > 0 && string(expRaw) != "null" {
		var exp domain.ServiceExposure
		if json.Unmarshal(expRaw, &exp) == nil {
			s.Exposure = &exp
		}
	}
	if len(auditRaw) > 0 && string(auditRaw) != "null" {
		var aud domain.ServiceExposureAudit
		if json.Unmarshal(auditRaw, &aud) == nil {
			s.ExposureAudit = &aud
		}
	}
	return s, nil
}

const serviceSelectSQL = `
	SELECT s.id, s.owner_user_id, s.repository_id, r.display_name,
	       s.public_name, s.description, s.audience_kind, s.audience_target, s.state,
	       s.exposure, s.exposure_measured_at, s.exposure_measured_by, s.exposure_audit,
	       s.created_at, s.created_by, s.updated_at,
	       s.published_at, s.published_by, s.withdrawn_at, s.withdrawn_by
	FROM published_services s
	JOIN repositories r ON r.id = s.repository_id`

func (r *ProjectsRepo) CreatePublishedService(ctx context.Context, s domain.PublishedService) (domain.PublishedService, error) {
	var id int64
	err := r.q(ctx).QueryRow(ctx, `
		INSERT INTO published_services (
			owner_user_id, repository_id, public_name, description,
			audience_kind, audience_target, state, created_at, created_by, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,'draft',$7,$8,$7)
		RETURNING id`,
		s.OwnerUserID, s.RepositoryID, s.PublicName, s.Description,
		s.AudienceKind, s.AudienceTarget, s.CreatedAt.UTC(), s.CreatedBy,
	).Scan(&id)
	if err != nil {
		return domain.PublishedService{}, fmt.Errorf("create published service: %w", err)
	}
	return r.GetPublishedService(ctx, id)
}

func (r *ProjectsRepo) GetPublishedService(ctx context.Context, serviceID int64) (domain.PublishedService, error) {
	row := r.q(ctx).QueryRow(ctx, serviceSelectSQL+` WHERE s.id = $1`, serviceID)
	svc, err := scanService(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.PublishedService{}, domain.ErrNotFound
		}
		return domain.PublishedService{}, err
	}
	return svc, nil
}

func (r *ProjectsRepo) ListPublishedServices(ctx context.Context, ownerUserID int64, repoID *int64, state string) ([]domain.PublishedService, error) {
	query := serviceSelectSQL + ` WHERE s.owner_user_id = $1`
	args := []any{ownerUserID}
	idx := 2
	if repoID != nil {
		query += fmt.Sprintf(` AND s.repository_id = $%d`, idx)
		args = append(args, *repoID)
		idx++
	}
	if state != "" {
		query += fmt.Sprintf(` AND s.state = $%d`, idx)
		args = append(args, state)
	}
	query += ` ORDER BY s.updated_at DESC, s.id DESC`

	rows, err := r.q(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.PublishedService
	for rows.Next() {
		svc, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) UpdatePublishedServiceState(ctx context.Context, s domain.PublishedService) (domain.PublishedService, error) {
	var auditJSON []byte
	if s.ExposureAudit != nil {
		auditJSON, _ = json.Marshal(s.ExposureAudit)
	}
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE published_services
		SET state = $1, audience_kind = $2, audience_target = $3,
		    public_name = $4, description = $5,
		    published_at = $6, published_by = $7,
		    withdrawn_at = $8, withdrawn_by = $9,
		    exposure_audit = $10, updated_at = $11
		WHERE id = $12`,
		s.State, s.AudienceKind, s.AudienceTarget,
		s.PublicName, s.Description,
		s.PublishedAt, nullableText(s.PublishedBy),
		s.WithdrawnAt, nullableText(s.WithdrawnBy),
		auditJSON, s.UpdatedAt.UTC(), s.ID,
	)
	if err != nil {
		return domain.PublishedService{}, err
	}
	return r.GetPublishedService(ctx, s.ID)
}

func (r *ProjectsRepo) UpdatePublishedServiceExposure(
	ctx context.Context,
	serviceID int64,
	exp domain.ServiceExposure,
	measuredAt time.Time,
	measuredBy string,
	audit *domain.ServiceExposureAudit,
	now time.Time,
) (domain.PublishedService, error) {
	expJSON, _ := json.Marshal(exp)
	var auditJSON []byte
	if audit != nil {
		auditJSON, _ = json.Marshal(audit)
	}
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE published_services
		SET exposure = $1, exposure_measured_at = $2, exposure_measured_by = $3,
		    exposure_audit = $4, updated_at = $5
		WHERE id = $6`,
		expJSON, measuredAt.UTC(), measuredBy, auditJSON, now.UTC(), serviceID,
	)
	if err != nil {
		return domain.PublishedService{}, err
	}
	return r.GetPublishedService(ctx, serviceID)
}

// -- Repository mandates -----------------------------------------------------

func scanMandate(row pgx.Row) (domain.RepositoryMandate, error) {
	var (
		m         domain.RepositoryMandate
		revokedBy *string
	)
	err := row.Scan(
		&m.ID, &m.OwnerUserID, &m.RepositoryID, &m.Scope, &m.Exceptions,
		&m.GrantedAt, &m.GrantedBy, &m.RevokedAt, &revokedBy,
	)
	if err != nil {
		return domain.RepositoryMandate{}, err
	}
	m.RevokedBy = derefText(revokedBy)
	return m, nil
}

func (r *ProjectsRepo) SetRepositoryMandate(ctx context.Context, m domain.RepositoryMandate) (domain.RepositoryMandate, error) {
	// Revoke any previous active mandate on this repository.
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_mandates
		SET revoked_at = $1, revoked_by = $2
		WHERE repository_id = $3 AND revoked_at IS NULL`,
		m.GrantedAt.UTC(), m.GrantedBy, m.RepositoryID,
	); err != nil {
		return domain.RepositoryMandate{}, err
	}
	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_mandates (owner_user_id, repository_id, scope, exceptions, granted_at, granted_by)
		VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id, owner_user_id, repository_id, scope, exceptions, granted_at, granted_by, revoked_at, revoked_by`,
		m.OwnerUserID, m.RepositoryID, m.Scope, m.Exceptions, m.GrantedAt.UTC(), m.GrantedBy,
	)
	return scanMandate(row)
}

func (r *ProjectsRepo) RevokeRepositoryMandate(ctx context.Context, repoID int64, revokedBy string, now time.Time) (domain.RepositoryMandate, bool, error) {
	row := r.q(ctx).QueryRow(ctx, `
		UPDATE repository_mandates
		SET revoked_at = $1, revoked_by = $2
		WHERE id = (
			SELECT id FROM repository_mandates
			WHERE repository_id = $3 AND revoked_at IS NULL
			ORDER BY granted_at DESC, id DESC
			LIMIT 1
		)
		RETURNING id, owner_user_id, repository_id, scope, exceptions, granted_at, granted_by, revoked_at, revoked_by`,
		now.UTC(), revokedBy, repoID,
	)
	m, err := scanMandate(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositoryMandate{}, false, nil
		}
		return domain.RepositoryMandate{}, false, err
	}
	return m, true, nil
}

func (r *ProjectsRepo) GetActiveMandateForRepo(ctx context.Context, repoID int64) (*domain.RepositoryMandate, error) {
	row := r.q(ctx).QueryRow(ctx, `
		SELECT id, owner_user_id, repository_id, scope, exceptions, granted_at, granted_by, revoked_at, revoked_by
		FROM repository_mandates
		WHERE repository_id = $1 AND revoked_at IS NULL
		ORDER BY granted_at DESC, id DESC
		LIMIT 1`,
		repoID,
	)
	m, err := scanMandate(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

func (r *ProjectsRepo) ListActiveMandatesForOwner(ctx context.Context, ownerUserID int64) (map[int64]domain.RepositoryMandate, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT id, owner_user_id, repository_id, scope, exceptions, granted_at, granted_by, revoked_at, revoked_by
		FROM repository_mandates
		WHERE owner_user_id = $1 AND revoked_at IS NULL
		ORDER BY granted_at DESC, id DESC`,
		ownerUserID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]domain.RepositoryMandate)
	for rows.Next() {
		m, err := scanMandate(rows)
		if err != nil {
			return nil, err
		}
		if _, exists := out[m.RepositoryID]; !exists {
			out[m.RepositoryID] = m
		}
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListPublishedServicesForAudiences(ctx context.Context, teamTargets, linkTargets []string, excludeOwnerUserID int64) ([]domain.PublishedService, error) {
	lower := func(in []string) []string {
		seen := map[string]bool{}
		out := []string{}
		for _, t := range in {
			t = strings.ToLower(strings.TrimSpace(t))
			if t != "" && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
		return out
	}
	teams, links := lower(teamTargets), lower(linkTargets)
	if len(teams) == 0 && len(links) == 0 {
		return []domain.PublishedService{}, nil
	}
	rows, err := r.q(ctx).Query(ctx, serviceSelectSQL+`
		WHERE s.state = 'published'
		  AND ((s.audience_kind = 'team' AND lower(s.audience_target) = ANY($1::text[]))
		    OR (s.audience_kind = 'link' AND lower(s.audience_target) = ANY($2::text[])))
		  AND ($3::bigint = 0 OR s.owner_user_id <> $3)
		ORDER BY s.published_at DESC, s.id DESC`, teams, links, excludeOwnerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.PublishedService{}
	for rows.Next() {
		svc, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListUserTeams(ctx context.Context, userID int64) ([]domain.TeamInfo, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT t.id, t.name
		FROM team_members tm
		JOIN teams t ON t.id = tm.team_id
		JOIN memberships mb ON mb.organization_id = t.organization_id AND mb.user_id = tm.user_id
		WHERE tm.user_id = $1 AND mb.role <> 'guest'
		ORDER BY t.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.TeamInfo{}
	for rows.Next() {
		var t domain.TeamInfo
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListLiaisonAudiences(ctx context.Context, sessionID int64, now time.Time) ([]string, []string, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT av.id, av.team_id, t.name
		FROM availabilities av
		JOIN teams t ON t.id = av.team_id
		JOIN agents a ON a.id = av.agent_id
		JOIN machines mc ON mc.id = a.machine_id
		WHERE av.liaison_session_id = $1
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > $2)
		  AND EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = av.team_id AND tm.user_id = mc.owner_user_id)`,
		sessionID, now.UTC())
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	teams, links := []string{}, []string{}
	for rows.Next() {
		var aid, tid int64
		var name string
		if err := rows.Scan(&aid, &tid, &name); err != nil {
			return nil, nil, err
		}
		name = strings.TrimSpace(name)
		teams = append(teams, strconv.FormatInt(tid, 10))
		links = append(links, strconv.FormatInt(aid, 10), "availability:"+strconv.FormatInt(aid, 10), strconv.FormatInt(tid, 10))
		if name != "" {
			teams = append(teams, name)
			links = append(links, name)
		}
	}
	return teams, links, rows.Err()
}

func (r *ProjectsRepo) ListForgeAliases(ctx context.Context, ownerUserID int64) ([]domain.ForgeAlias, error) {
	rows, err := r.q(ctx).Query(ctx, `SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1 ORDER BY id`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ForgeAlias{}
	for rows.Next() {
		var f domain.ForgeAlias
		if err := rows.Scan(&f.AliasHost, &f.CanonicalHost); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
