package postgres

// ProjectsRepo core: struct, constructor, interface checks, shared scan helpers,
// repository CRUD, key promotion and aliases.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"time"
)

// ProjectsRepo implements ports.ProjectsRepository backed by PostgreSQL.
type ProjectsRepo struct {
	pool *pgxpool.Pool
}

var _ ports.ProjectsRepository = (*ProjectsRepo)(nil)

// NewProjectsRepo constructs a ProjectsRepo bound to pool.
func NewProjectsRepo(pool *pgxpool.Pool) *ProjectsRepo {
	return &ProjectsRepo{pool: pool}
}

func (r *ProjectsRepo) q(ctx context.Context) Querier {
	return QuerierFromContext(ctx, r.pool)
}

func derefText(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// -- Repositories & key aliases ----------------------------------------------

func scanRepository(row pgx.Row) (domain.Repository, error) {
	var (
		repo                                 domain.Repository
		verifiedBy, mark, markReason, markBy *string
		responderSuggested, mergedBy         *string
	)
	err := row.Scan(
		&repo.ID, &repo.OwnerUserID, &repo.CanonicalKey, &repo.DisplayName,
		&repo.Status, &repo.CurrentVersion, &repo.VerifiedAt, &verifiedBy,
		&mark, &markReason, &repo.MarkAt, &markBy,
		&repo.ResponderAgentID, &repo.ResponderConfirmed, &responderSuggested,
		&repo.MergedIntoID, &repo.MergedAt, &mergedBy,
		&repo.Spaces, &repo.AllSpaces, &repo.ClientZDR, &repo.NoSupervised, &repo.CreatedAt, &repo.UpdatedAt,
	)
	if err != nil {
		return domain.Repository{}, err
	}
	if repo.Spaces == nil {
		repo.Spaces = []string{}
	}
	repo.VerifiedBy = derefText(verifiedBy)
	repo.Mark = derefText(mark)
	repo.MarkReason = derefText(markReason)
	repo.MarkBy = derefText(markBy)
	repo.ResponderSuggested = derefText(responderSuggested)
	repo.MergedBy = derefText(mergedBy)
	return repo, nil
}

const repoReturningCols = `
	id, owner_user_id, canonical_key, display_name, status, current_version,
	verified_at, verified_by, mark, mark_reason, mark_at, mark_by,
	responder_agent_id, responder_confirmed, responder_suggested,
	merged_into_id, merged_at, merged_by, '{}'::text[], all_spaces, client_zdr, no_supervised, created_at, updated_at`

func repoSelectColsFor(alias string) string {
	p := ""
	idRef := "repositories.id"
	if alias != "" {
		p = alias + "."
		idRef = alias + ".id"
	}
	return p + "id, " + p + "owner_user_id, " + p + "canonical_key, " + p + "display_name, " + p + "status, " + p + "current_version, " +
		p + "verified_at, " + p + "verified_by, " + p + "mark, " + p + "mark_reason, " + p + "mark_at, " + p + "mark_by, " +
		p + "responder_agent_id, " + p + "responder_confirmed, " + p + "responder_suggested, " +
		p + "merged_into_id, " + p + "merged_at, " + p + "merged_by, " +
		"ARRAY(SELECT s.key FROM repository_spaces rs JOIN spaces s ON s.id = rs.space_id WHERE rs.repository_id = " + idRef + " ORDER BY s.key ASC), " +
		p + "all_spaces, " + p + "client_zdr, " + p + "no_supervised, " + p + "created_at, " + p + "updated_at"
}

func (r *ProjectsRepo) CreateRepository(ctx context.Context, in domain.Repository) (domain.Repository, error) {
	status := in.Status
	if status == "" {
		status = "active"
	}
	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, all_spaces, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+repoReturningCols,
		in.OwnerUserID, in.CanonicalKey, in.DisplayName, status, in.AllSpaces, in.CreatedAt.UTC(), in.UpdatedAt.UTC(),
	)
	repo, err := scanRepository(row)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Repository{}, fmt.Errorf("create repository: %w", domain.ErrConflict)
		}
		return domain.Repository{}, fmt.Errorf("create repository: %w", err)
	}
	return repo, nil
}

func (r *ProjectsRepo) GetRepository(ctx context.Context, id int64) (domain.Repository, error) {
	row := r.q(ctx).QueryRow(ctx, `SELECT `+repoSelectColsFor("")+` FROM repositories WHERE id = $1`, id)
	repo, err := scanRepository(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Repository{}, domain.ErrNotFound
		}
		return domain.Repository{}, fmt.Errorf("get repository %d: %w", id, err)
	}
	return repo, nil
}

func (r *ProjectsRepo) GetRepositoryByCanonicalKey(ctx context.Context, ownerUserID int64, key string) (domain.Repository, bool, error) {
	row := r.q(ctx).QueryRow(ctx, `
		SELECT `+repoSelectColsFor("")+`
		FROM repositories
		WHERE owner_user_id = $1 AND lower(canonical_key) = lower($2)
		LIMIT 1`,
		ownerUserID, key,
	)
	repo, err := scanRepository(row)
	if err == nil {
		return repo, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Repository{}, false, fmt.Errorf("get repository by canonical key: %w", err)
	}

	row = r.q(ctx).QueryRow(ctx, `
		SELECT `+repoSelectColsFor("r")+`
		FROM repositories r
		JOIN repository_key_aliases a ON a.repository_id = r.id
		WHERE a.owner_user_id = $1 AND lower(a.alias_key) = lower($2)
		LIMIT 1`,
		ownerUserID, key,
	)
	repo, err = scanRepository(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Repository{}, false, nil
		}
		return domain.Repository{}, false, fmt.Errorf("get repository by alias key: %w", err)
	}
	return repo, true, nil
}

func prefixCols(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

func (r *ProjectsRepo) GetRepositoryByName(ctx context.Context, ownerUserID int64, name string) (domain.Repository, bool, error) {
	row := r.q(ctx).QueryRow(ctx, `
		SELECT `+repoSelectColsFor("")+`
		FROM repositories
		WHERE owner_user_id = $1 AND lower(display_name) = lower($2) AND merged_into_id IS NULL
		LIMIT 1`,
		ownerUserID, strings.TrimSpace(name),
	)
	repo, err := scanRepository(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Repository{}, false, nil
		}
		return domain.Repository{}, false, fmt.Errorf("get repository by name: %w", err)
	}
	return repo, true, nil
}

func (r *ProjectsRepo) ListRepositories(ctx context.Context, ownerUserID int64, includeMerged bool) ([]domain.Repository, error) {
	query := `SELECT ` + repoSelectColsFor("") + ` FROM repositories WHERE owner_user_id = $1`
	if !includeMerged {
		query += ` AND merged_into_id IS NULL`
	}
	query += ` ORDER BY lower(display_name), id`

	rows, err := r.q(ctx).Query(ctx, query, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	defer rows.Close()

	var out []domain.Repository
	for rows.Next() {
		repo, err := scanRepository(rows)
		if err != nil {
			return nil, fmt.Errorf("scan repository: %w", err)
		}
		out = append(out, repo)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) releaseMergedCanonicalKey(ctx context.Context, ownerUserID, targetRepoID int64, canonicalKey string, now time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET canonical_key = left('merged:' || id::text || ':' || canonical_key, 512),
		    updated_at = $4
		WHERE owner_user_id = $1
		  AND lower(canonical_key) = lower($2)
		  AND merged_into_id = $3`,
		ownerUserID, canonicalKey, targetRepoID, now.UTC(),
	)
	return err
}

func (r *ProjectsRepo) releaseMergedDisplayName(ctx context.Context, ownerUserID, targetRepoID int64, displayName string, now time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET display_name = left(display_name, 170) || ' (merged #' || id::text || ')',
		    updated_at = $4
		WHERE owner_user_id = $1
		  AND lower(display_name) = lower($2)
		  AND merged_into_id = $3`,
		ownerUserID, displayName, targetRepoID, now.UTC(),
	)
	return err
}

func (r *ProjectsRepo) UpdateRepositoryKeys(ctx context.Context, ownerUserID, repoID int64, canonicalKey string, aliases []string, now time.Time) error {
	if err := r.releaseMergedCanonicalKey(ctx, ownerUserID, repoID, canonicalKey, now); err != nil {
		return fmt.Errorf("release merged canonical key: %w", err)
	}
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories SET canonical_key = $1, updated_at = $2 WHERE id = $3 AND owner_user_id = $4`,
		canonicalKey, now.UTC(), repoID, ownerUserID,
	); err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("update canonical key: %w", domain.ErrConflict)
		}
		return fmt.Errorf("update canonical key: %w", err)
	}
	if _, err := r.q(ctx).Exec(ctx, `DELETE FROM repository_key_aliases WHERE repository_id = $1`, repoID); err != nil {
		return fmt.Errorf("clear key aliases: %w", err)
	}
	for _, a := range aliases {
		clean := strings.TrimSpace(a)
		if clean == "" || strings.EqualFold(clean, canonicalKey) {
			continue
		}
		if _, err := r.q(ctx).Exec(ctx, `
			INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (owner_user_id, alias_key) DO NOTHING`,
			ownerUserID, repoID, clean, now.UTC(),
		); err != nil {
			return fmt.Errorf("insert key alias: %w", err)
		}
	}
	return nil
}

func (r *ProjectsRepo) PromoteRepositoryCanonicalKey(ctx context.Context, ownerUserID, repoID int64, newCanonicalKey, oldCanonicalKey string, now time.Time) error {
	var conflictID int64
	err := r.q(ctx).QueryRow(ctx, `
		SELECT repository_id FROM repository_key_aliases
		WHERE owner_user_id = $1 AND lower(alias_key) = lower($2) AND repository_id <> $3
		LIMIT 1`,
		ownerUserID, newCanonicalKey, repoID,
	).Scan(&conflictID)
	if err == nil {
		return fmt.Errorf("promote canonical key alias conflict: %w", domain.ErrConflict)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check key alias conflict: %w", err)
	}

	if err := r.releaseMergedCanonicalKey(ctx, ownerUserID, repoID, newCanonicalKey, now); err != nil {
		return fmt.Errorf("release merged canonical key: %w", err)
	}
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories SET canonical_key = $1, updated_at = $2 WHERE id = $3 AND owner_user_id = $4`,
		newCanonicalKey, now.UTC(), repoID, ownerUserID,
	); err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("promote canonical key: %w", domain.ErrConflict)
		}
		return fmt.Errorf("promote canonical key: %w", err)
	}
	if _, err := r.q(ctx).Exec(ctx, `
		DELETE FROM repository_key_aliases
		WHERE owner_user_id = $1 AND repository_id = $2 AND lower(alias_key) = lower($3)`,
		ownerUserID, repoID, newCanonicalKey,
	); err != nil {
		return fmt.Errorf("remove promoted key alias: %w", err)
	}
	if old := strings.TrimSpace(oldCanonicalKey); old != "" && !strings.EqualFold(old, newCanonicalKey) {
		if _, err := r.q(ctx).Exec(ctx, `
			INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (owner_user_id, alias_key) DO NOTHING`,
			ownerUserID, repoID, old, now.UTC(),
		); err != nil {
			return fmt.Errorf("record previous canonical key alias: %w", err)
		}
	}
	return nil
}

// UpdateRepositoryDisplayNameIfAvailable gives the project the first free name among the
// candidates. The sheets of the owner's other projects that refer to it by name follow.
func (r *ProjectsRepo) UpdateRepositoryDisplayNameIfAvailable(ctx context.Context, ownerUserID, repoID int64, candidates []string, now time.Time) (string, bool, error) {
	var oldName string
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT display_name FROM repositories WHERE id = $1 AND owner_user_id = $2 FOR UPDATE`,
		repoID, ownerUserID,
	).Scan(&oldName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read repository display name: %w", err)
	}
	for _, raw := range candidates {
		cand := strings.TrimSpace(raw)
		if cand == "" {
			continue
		}
		if err := r.releaseMergedDisplayName(ctx, ownerUserID, repoID, cand, now); err != nil {
			return "", false, fmt.Errorf("release merged display name: %w", err)
		}
		tag, err := r.q(ctx).Exec(ctx, `
			UPDATE repositories
			SET display_name = $1, updated_at = $2
			WHERE id = $3 AND owner_user_id = $4
			  AND NOT EXISTS (
				SELECT 1 FROM repositories other
				WHERE other.owner_user_id = $4
				  AND other.id <> $3
				  AND lower(other.display_name) = lower($1)
			  )`,
			cand, now.UTC(), repoID, ownerUserID,
		)
		if err != nil {
			if isUniqueViolation(err) {
				return "", false, fmt.Errorf("update repository display name: %w", domain.ErrConflict)
			}
			return "", false, fmt.Errorf("update repository display name: %w", err)
		}
		if tag.RowsAffected() == 1 {
			if err := r.followRenamedReferences(ctx, ownerUserID, repoID, oldName, cand); err != nil {
				return "", false, err
			}
			return cand, true, nil
		}
	}
	return "", false, nil
}

// followRenamedReferences replaces a project's old name by its new one in the current
// sheets that refer to it. Past versions keep what they said.
func (r *ProjectsRepo) followRenamedReferences(ctx context.Context, ownerUserID, repoID int64, oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_sheet_versions v
		SET references_data = f.refs
		FROM (
			SELECT sv.id, jsonb_agg(
				CASE WHEN lower(e.ref->>'target_display_name') = lower($2)
				      AND COALESCE((e.ref->>'target_repository_id')::bigint, $3) = $3
				     THEN jsonb_set(e.ref, '{target_display_name}', to_jsonb($4::text))
				     ELSE e.ref END
				ORDER BY e.ord) AS refs
			FROM repository_sheet_versions sv
			JOIN repositories o ON o.id = sv.repository_id AND o.current_version = sv.version
			CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(sv.references_data) = 'array' THEN sv.references_data ELSE '[]'::jsonb END
			) WITH ORDINALITY AS e(ref, ord)
			WHERE o.owner_user_id = $1
			GROUP BY sv.id
		) f
		WHERE v.id = f.id AND v.references_data IS DISTINCT FROM f.refs`,
		ownerUserID, oldName, repoID, newName,
	); err != nil {
		return fmt.Errorf("follow renamed references: %w", err)
	}
	return nil
}

// UpdateRepositoryClientZDR sets or lifts the "client under zero data retention" mark.
func (r *ProjectsRepo) UpdateRepositoryClientZDR(ctx context.Context, ownerUserID, repoID int64, clientZDR bool, now time.Time) error {
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories SET client_zdr = $1, updated_at = $2 WHERE id = $3 AND owner_user_id = $4`,
		clientZDR, now.UTC(), repoID, ownerUserID,
	); err != nil {
		return fmt.Errorf("update client zdr mark: %w", err)
	}
	return nil
}

// UpdateRepositoryNoSupervised turns the "no supervised subscription" setting on or off.
func (r *ProjectsRepo) UpdateRepositoryNoSupervised(ctx context.Context, ownerUserID, repoID int64, noSupervised bool, now time.Time) error {
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories SET no_supervised = $1, updated_at = $2 WHERE id = $3 AND owner_user_id = $4`,
		noSupervised, now.UTC(), repoID, ownerUserID,
	); err != nil {
		return fmt.Errorf("update no supervised setting: %w", err)
	}
	return nil
}

func (r *ProjectsRepo) UpdateRepositorySheetMeta(ctx context.Context, repoID int64, version int, status string, clearMark bool, now time.Time) error {
	if clearMark {
		_, err := r.q(ctx).Exec(ctx, `
			UPDATE repositories
			SET current_version = $1, status = $2, mark = NULL, mark_reason = NULL, mark_at = NULL, mark_by = NULL, updated_at = $3
			WHERE id = $4`,
			version, status, now.UTC(), repoID,
		)
		return err
	}
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories SET current_version = $1, status = $2, updated_at = $3 WHERE id = $4`,
		version, status, now.UTC(), repoID,
	)
	return err
}

func (r *ProjectsRepo) VerifyRepository(ctx context.Context, repoID int64, verifiedBy string, now time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET verified_at = $1, verified_by = $2, updated_at = $1
		WHERE id = $3`,
		now.UTC(), nullableText(verifiedBy), repoID,
	)
	return err
}

func (r *ProjectsRepo) MarkRepository(ctx context.Context, repoID int64, mark, reason, by string, now time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET mark = $1, mark_reason = $2, mark_at = $3, mark_by = $4, updated_at = $3
		WHERE id = $5`,
		nullableText(mark), nullableText(reason), now.UTC(), nullableText(by), repoID,
	)
	return err
}

func (r *ProjectsRepo) ListKeyAliasesForOwner(ctx context.Context, ownerUserID int64) (map[int64][]string, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT repository_id, alias_key FROM repository_key_aliases
		WHERE owner_user_id = $1 ORDER BY alias_key`,
		ownerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("list key aliases for owner: %w", err)
	}
	defer rows.Close()
	out := make(map[int64][]string)
	for rows.Next() {
		var rid int64
		var key string
		if err := rows.Scan(&rid, &key); err != nil {
			return nil, err
		}
		out[rid] = append(out[rid], key)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListKeyAliasesForRepo(ctx context.Context, repoID int64) ([]string, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT alias_key FROM repository_key_aliases WHERE repository_id = $1 ORDER BY alias_key`,
		repoID,
	)
	if err != nil {
		return nil, fmt.Errorf("list key aliases for repo: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// -- Sheet versions ----------------------------------------------------------

func (r *ProjectsRepo) ListDisputedRepositories(ctx context.Context, ownerUserID int64) ([]domain.Repository, error) {
	rows, err := r.q(ctx).Query(ctx, `SELECT `+repoSelectColsFor("")+` FROM repositories
		WHERE owner_user_id = $1 AND merged_into_id IS NULL AND mark = 'disputed' AND mark_at IS NOT NULL
		ORDER BY id`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Repository{}
	for rows.Next() {
		repo, err := scanRepository(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, repo)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ClearRepositoryMark(ctx context.Context, repoID int64, now time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET mark = NULL, mark_reason = NULL, mark_at = NULL, mark_by = NULL, updated_at = $1
		WHERE id = $2`, now.UTC(), repoID)
	return err
}

func (r *ProjectsRepo) HasDisputeAlertFor(ctx context.Context, repoID int64, disputeAt time.Time) (bool, error) {
	var ok bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM repository_alerts
		WHERE repository_id = $1 AND kind = 'dispute_unanswered' AND dispute_at = $2)`,
		repoID, disputeAt.UTC()).Scan(&ok)
	return ok, err
}
