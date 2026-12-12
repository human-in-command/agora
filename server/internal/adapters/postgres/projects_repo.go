package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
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

const sheetVersionCols = `
	id, repository_id, version, title, mission, purpose, what_to_ask,
	responsibilities, out_of_scope, status, references_data, project_key,
	author_kind, author_label, author_agent_id, author_session_id, author_machine,
	reason, preflight_ok, preflight_issues, restored_from, created_at`

func scanSheetVersion(row pgx.Row) (domain.RepositorySheetVersion, error) {
	var (
		v                              domain.RepositorySheetVersion
		wtaRaw, oosRaw, refsRaw, pfRaw []byte
		authorMachine                  *string
	)
	err := row.Scan(
		&v.ID, &v.RepositoryID, &v.Version, &v.Title, &v.Mission, &v.Purpose, &wtaRaw,
		&v.Responsibilities, &oosRaw, &v.Status, &refsRaw, &v.ProjectKey,
		&v.AuthorKind, &v.AuthorLabel, &v.AuthorAgentID, &v.AuthorSessionID, &authorMachine,
		&v.Reason, &v.PreflightOK, &pfRaw, &v.RestoredFrom, &v.CreatedAt,
	)
	if err != nil {
		return domain.RepositorySheetVersion{}, err
	}
	v.AuthorMachine = derefText(authorMachine)
	_ = json.Unmarshal(wtaRaw, &v.WhatToAsk)
	_ = json.Unmarshal(oosRaw, &v.OutOfScope)
	_ = json.Unmarshal(refsRaw, &v.References)
	_ = json.Unmarshal(pfRaw, &v.PreflightIssues)
	if v.WhatToAsk == nil {
		v.WhatToAsk = []string{}
	}
	if v.OutOfScope == nil {
		v.OutOfScope = []string{}
	}
	if v.References == nil {
		v.References = []domain.ReferenceEntry{}
	}
	if v.PreflightIssues == nil {
		v.PreflightIssues = []domain.PreflightIssue{}
	}
	return v, nil
}

func (r *ProjectsRepo) CreateSheetVersion(ctx context.Context, v domain.RepositorySheetVersion) (domain.RepositorySheetVersion, error) {
	wta := v.WhatToAsk
	if wta == nil {
		wta = []string{}
	}
	oos := v.OutOfScope
	if oos == nil {
		oos = []string{}
	}
	refs := v.References
	if refs == nil {
		refs = []domain.ReferenceEntry{}
	}
	issues := v.PreflightIssues
	if issues == nil {
		issues = []domain.PreflightIssue{}
	}
	wtaJSON, _ := json.Marshal(wta)
	oosJSON, _ := json.Marshal(oos)
	refsJSON, _ := json.Marshal(refs)
	pfJSON, _ := json.Marshal(issues)

	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_sheet_versions (
			repository_id, version, title, mission, purpose, what_to_ask,
			responsibilities, out_of_scope, status, references_data, project_key,
			author_kind, author_label, author_agent_id, author_session_id, author_machine,
			reason, preflight_ok, preflight_issues, restored_from, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		RETURNING `+sheetVersionCols,
		v.RepositoryID, v.Version, v.Title, v.Mission, v.Purpose, wtaJSON,
		v.Responsibilities, oosJSON, v.Status, refsJSON, v.ProjectKey,
		v.AuthorKind, v.AuthorLabel, v.AuthorAgentID, v.AuthorSessionID, nullableText(v.AuthorMachine),
		v.Reason, v.PreflightOK, pfJSON, v.RestoredFrom, v.CreatedAt.UTC(),
	)
	out, err := scanSheetVersion(row)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.RepositorySheetVersion{}, fmt.Errorf("create sheet version: %w", domain.ErrConflict)
		}
		return domain.RepositorySheetVersion{}, fmt.Errorf("create sheet version: %w", err)
	}
	return out, nil
}

func (r *ProjectsRepo) GetSheetVersion(ctx context.Context, repoID int64, version int) (domain.RepositorySheetVersion, error) {
	row := r.q(ctx).QueryRow(ctx, `
		SELECT `+sheetVersionCols+` FROM repository_sheet_versions
		WHERE repository_id = $1 AND version = $2`,
		repoID, version,
	)
	v, err := scanSheetVersion(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositorySheetVersion{}, domain.ErrNotFound
		}
		return domain.RepositorySheetVersion{}, fmt.Errorf("get sheet version: %w", err)
	}
	return v, nil
}

func (r *ProjectsRepo) ListSheetVersions(ctx context.Context, repoID int64) ([]domain.RepositorySheetVersion, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT `+sheetVersionCols+` FROM repository_sheet_versions
		WHERE repository_id = $1 ORDER BY version DESC`,
		repoID,
	)
	if err != nil {
		return nil, fmt.Errorf("list sheet versions: %w", err)
	}
	defer rows.Close()
	var out []domain.RepositorySheetVersion
	for rows.Next() {
		v, err := scanSheetVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListLatestSheetVersionsForOwner(ctx context.Context, ownerUserID int64) (map[int64]domain.RepositorySheetVersion, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT `+prefixCols("v", sheetVersionCols)+`
		FROM repository_sheet_versions v
		JOIN repositories r ON r.id = v.repository_id AND r.current_version = v.version
		WHERE r.owner_user_id = $1`,
		ownerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("list latest sheet versions: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]domain.RepositorySheetVersion)
	for rows.Next() {
		v, err := scanSheetVersion(rows)
		if err != nil {
			return nil, err
		}
		out[v.RepositoryID] = v
	}
	return out, rows.Err()
}

// -- Presences, machines, ZDR & activity -------------------------------------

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

func (r *ProjectsRepo) ListZDRChoicesForOwner(ctx context.Context, ownerUserID int64) (map[int64]map[string]string, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT ic.machine_id, ic.key, ic.state
		FROM inventory_choices ic
		JOIN machines m ON m.id = ic.machine_id
		WHERE m.owner_user_id = $1 AND ic.kind = 'repository_zdr'
		ORDER BY ic.decided_at, ic.id`,
		ownerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("list zdr choices: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]map[string]string)
	for rows.Next() {
		var mid int64
		var key, state string
		if err := rows.Scan(&mid, &key, &state); err != nil {
			return nil, err
		}
		if out[mid] == nil {
			out[mid] = make(map[string]string)
		}
		out[mid][domain.RepoPathKey(key)] = state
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

func scanAlert(row pgx.Row) (domain.RepositoryAlert, error) {
	var (
		a          domain.RepositoryAlert
		diffRaw    []byte
		resolvedBy *string
		resolution *string
	)
	err := row.Scan(
		&a.ID, &a.OwnerUserID, &a.RepositoryID, &a.Kind,
		&a.BaseVersion, &a.NewVersion, &a.ActorLabel, &a.Reason,
		&diffRaw, &a.DisputeAt, &a.CreatedAt, &a.ResolvedAt, &resolvedBy, &resolution,
	)
	if err != nil {
		return domain.RepositoryAlert{}, err
	}
	a.ResolvedBy = derefText(resolvedBy)
	a.Resolution = derefText(resolution)
	if len(diffRaw) > 0 {
		_ = json.Unmarshal(diffRaw, &a.Diff)
	}
	return a, nil
}

const alertCols = `
	id, owner_user_id, repository_id, kind, base_version, new_version,
	actor_label, reason, diff, dispute_at, created_at, resolved_at, resolved_by, resolution`

func (r *ProjectsRepo) CreateAlert(ctx context.Context, a domain.RepositoryAlert) (domain.RepositoryAlert, error) {
	diff := a.Diff
	if diff == nil {
		diff = []domain.SheetDiffEntry{}
	}
	diffJSON, _ := json.Marshal(diff)
	row := r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_alerts (
			owner_user_id, repository_id, kind, base_version, new_version,
			actor_label, reason, diff, dispute_at, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING `+alertCols,
		a.OwnerUserID, a.RepositoryID, a.Kind, a.BaseVersion, a.NewVersion,
		a.ActorLabel, a.Reason, diffJSON, a.DisputeAt, a.CreatedAt.UTC(),
	)
	return scanAlert(row)
}

func (r *ProjectsRepo) GetAlert(ctx context.Context, alertID int64) (domain.RepositoryAlert, error) {
	row := r.q(ctx).QueryRow(ctx, `SELECT `+alertCols+` FROM repository_alerts WHERE id = $1`, alertID)
	a, err := scanAlert(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositoryAlert{}, domain.ErrNotFound
		}
		return domain.RepositoryAlert{}, err
	}
	return a, nil
}

func (r *ProjectsRepo) ListOpenAlertsForRepo(ctx context.Context, repoID int64) ([]domain.RepositoryAlert, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT `+alertCols+` FROM repository_alerts
		WHERE repository_id = $1 AND resolved_at IS NULL ORDER BY created_at DESC`,
		repoID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RepositoryAlert
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ListOpenAlertsForOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.RepositoryAlert, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT `+alertCols+` FROM repository_alerts
		WHERE owner_user_id = $1 AND resolved_at IS NULL ORDER BY created_at DESC`,
		ownerUserID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]domain.RepositoryAlert)
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out[a.RepositoryID] = append(out[a.RepositoryID], a)
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) ResolveAlert(ctx context.Context, alertID int64, resolvedBy, resolution string, now time.Time) (domain.RepositoryAlert, error) {
	row := r.q(ctx).QueryRow(ctx, `
		UPDATE repository_alerts
		SET resolved_at = $1, resolved_by = $2, resolution = $3
		WHERE id = $4
		RETURNING `+alertCols,
		now.UTC(), resolvedBy, resolution, alertID,
	)
	a, err := scanAlert(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositoryAlert{}, domain.ErrNotFound
		}
		return domain.RepositoryAlert{}, err
	}
	return a, nil
}

// -- Reversible merges -------------------------------------------------------

func (r *ProjectsRepo) MergeRepositories(ctx context.Context, ownerUserID, targetID, sourceID int64, mergedBy string, now time.Time) (domain.RepositoryMerge, error) {
	target, err := r.GetRepository(ctx, targetID)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}
	src, err := r.GetRepository(ctx, sourceID)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}

	// Collect source aliases + canonical key to transfer to target.
	srcAliases, err := r.ListKeyAliasesForRepo(ctx, sourceID)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}
	transferred := make([]string, 0, len(srcAliases)+1)
	transferred = append(transferred, src.CanonicalKey)
	transferred = append(transferred, srcAliases...)

	// Move existing aliases from source to target.
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_key_aliases SET repository_id = $1 WHERE repository_id = $2`,
		targetID, sourceID,
	); err != nil {
		return domain.RepositoryMerge{}, fmt.Errorf("transfer aliases: %w", err)
	}
	// Insert source canonical key as an alias on target.
	if _, err := r.q(ctx).Exec(ctx, `
		INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (owner_user_id, alias_key) DO NOTHING`,
		ownerUserID, targetID, src.CanonicalKey, now.UTC(),
	); err != nil {
		return domain.RepositoryMerge{}, fmt.Errorf("insert canonical alias: %w", err)
	}

	// Copy presences from source to target where target lacks that machine.
	srcPresences, err := r.ListPresencesForRepo(ctx, sourceID)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}
	targetPresences, err := r.ListPresencesForRepo(ctx, targetID)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}
	targetMachines := make(map[int64]bool, len(targetPresences))
	for _, tp := range targetPresences {
		targetMachines[tp.MachineID] = true
	}
	copied := make([]int64, 0)
	for _, sp := range srcPresences {
		if targetMachines[sp.MachineID] {
			continue
		}
		if _, err := r.q(ctx).Exec(ctx, `
			INSERT INTO repository_presences (repository_id, machine_id, path, role, updated_at, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (repository_id, machine_id) DO NOTHING`,
			targetID, sp.MachineID, sp.Path, sp.Role, now.UTC(), mergedBy,
		); err != nil {
			return domain.RepositoryMerge{}, fmt.Errorf("copy presence: %w", err)
		}
		copied = append(copied, sp.MachineID)
	}

	// Merge spaces and all_spaces onto the surviving target repository so absorbing
	// a classified repository never drops its spaces or all_spaces visibility.
	mergedSpaces := domain.MergeSpaceSets(
		domain.SpaceSet{Keys: target.Spaces, AllSpaces: target.AllSpaces},
		domain.SpaceSet{Keys: src.Spaces, AllSpaces: src.AllSpaces},
	)
	if _, err := r.q(ctx).Exec(ctx, `
		INSERT INTO repository_spaces (repository_id, space_id)
		SELECT $1, space_id FROM repository_spaces WHERE repository_id = $2
		ON CONFLICT (repository_id, space_id) DO NOTHING`,
		targetID, sourceID,
	); err != nil {
		return domain.RepositoryMerge{}, fmt.Errorf("merge repository spaces: %w", err)
	}
	if mergedSpaces.AllSpaces && !target.AllSpaces {
		if _, err := r.q(ctx).Exec(ctx, `
			UPDATE repositories
			SET all_spaces = TRUE, updated_at = $1
			WHERE id = $2`,
			now.UTC(), targetID,
		); err != nil {
			return domain.RepositoryMerge{}, fmt.Errorf("merge repository all_spaces: %w", err)
		}
	}

	// The target keeps the marks of both projects.
	if (src.ClientZDR && !target.ClientZDR) || (src.NoSupervised && !target.NoSupervised) {
		if _, err := r.q(ctx).Exec(ctx, `
			UPDATE repositories
			SET client_zdr = client_zdr OR $1, no_supervised = no_supervised OR $2, updated_at = $3
			WHERE id = $4`,
			src.ClientZDR, src.NoSupervised, now.UTC(), targetID,
		); err != nil {
			return domain.RepositoryMerge{}, fmt.Errorf("merge project marks: %w", err)
		}
	}

	// Mark source repository as merged into target.
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET merged_into_id = $1, merged_at = $2, merged_by = $3, updated_at = $2
		WHERE id = $4`,
		targetID, now.UTC(), mergedBy, sourceID,
	); err != nil {
		return domain.RepositoryMerge{}, fmt.Errorf("mark repository merged: %w", err)
	}

	aliasesJSON, _ := json.Marshal(transferred)
	copiedJSON, _ := json.Marshal(copied)
	var merge domain.RepositoryMerge
	err = r.q(ctx).QueryRow(ctx, `
		INSERT INTO repository_merges (
			owner_user_id, source_repository_id, target_repository_id,
			transferred_aliases, copied_presences, merged_at, merged_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id, owner_user_id, source_repository_id, target_repository_id, merged_at, merged_by`,
		ownerUserID, sourceID, targetID, aliasesJSON, copiedJSON, now.UTC(), mergedBy,
	).Scan(&merge.ID, &merge.OwnerUserID, &merge.SourceRepositoryID, &merge.TargetRepositoryID, &merge.MergedAt, &merge.MergedBy)
	if err != nil {
		return domain.RepositoryMerge{}, fmt.Errorf("record repository merge: %w", err)
	}
	merge.TransferredAliases = transferred
	merge.CopiedPresences = copied
	return merge, nil
}

func (r *ProjectsRepo) UnmergeRepository(ctx context.Context, ownerUserID, sourceID int64, revertedBy string, now time.Time) (domain.RepositoryMerge, error) {
	var (
		merge      domain.RepositoryMerge
		aliasesRaw []byte
		copiedRaw  []byte
	)
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, owner_user_id, source_repository_id, target_repository_id,
		       transferred_aliases, copied_presences, merged_at, merged_by
		FROM repository_merges
		WHERE owner_user_id = $1 AND source_repository_id = $2 AND reverted_at IS NULL
		ORDER BY merged_at DESC, id DESC
		LIMIT 1`,
		ownerUserID, sourceID,
	).Scan(
		&merge.ID, &merge.OwnerUserID, &merge.SourceRepositoryID, &merge.TargetRepositoryID,
		&aliasesRaw, &copiedRaw, &merge.MergedAt, &merge.MergedBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositoryMerge{}, domain.ErrNotFound
		}
		return domain.RepositoryMerge{}, fmt.Errorf("find active merge: %w", err)
	}
	_ = json.Unmarshal(aliasesRaw, &merge.TransferredAliases)
	_ = json.Unmarshal(copiedRaw, &merge.CopiedPresences)

	src, err := r.GetRepository(ctx, sourceID)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}

	restoredKey, keyReleased := domain.RestoreReleasedCanonicalKey(sourceID, src.CanonicalKey, merge.TransferredAliases)
	restoredName, nameReleased := domain.RestoreReleasedDisplayName(sourceID, src.DisplayName)

	// Refuse before mutating anything if the target (or another repository) still occupies
	// the original canonical key or display name that was released during the merge.
	if keyReleased {
		var conflictID int64
		err := r.q(ctx).QueryRow(ctx, `
			SELECT id FROM repositories
			WHERE owner_user_id = $1 AND id <> $2 AND lower(canonical_key) = lower($3)
			LIMIT 1`,
			ownerUserID, sourceID, restoredKey,
		).Scan(&conflictID)
		if err == nil {
			return domain.RepositoryMerge{}, fmt.Errorf("unmerge canonical key conflict: %w", domain.ErrConflict)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositoryMerge{}, fmt.Errorf("check unmerge canonical key conflict: %w", err)
		}
	}
	if nameReleased {
		var conflictID int64
		err := r.q(ctx).QueryRow(ctx, `
			SELECT id FROM repositories
			WHERE owner_user_id = $1 AND id <> $2 AND lower(display_name) = lower($3)
			LIMIT 1`,
			ownerUserID, sourceID, restoredName,
		).Scan(&conflictID)
		if err == nil {
			return domain.RepositoryMerge{}, fmt.Errorf("unmerge display name conflict: %w", domain.ErrConflict)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.RepositoryMerge{}, fmt.Errorf("check unmerge display name conflict: %w", err)
		}
	}

	// Remove source's canonical key alias from target and move remaining transferred aliases back.
	for _, a := range merge.TransferredAliases {
		if strings.EqualFold(a, restoredKey) {
			if _, err := r.q(ctx).Exec(ctx, `
				DELETE FROM repository_key_aliases
				WHERE repository_id = $1 AND lower(alias_key) = lower($2)`,
				merge.TargetRepositoryID, a,
			); err != nil {
				return domain.RepositoryMerge{}, fmt.Errorf("delete restored canonical key alias: %w", err)
			}
		} else {
			if _, err := r.q(ctx).Exec(ctx, `
				UPDATE repository_key_aliases SET repository_id = $1
				WHERE repository_id = $2 AND lower(alias_key) = lower($3)`,
				sourceID, merge.TargetRepositoryID, a,
			); err != nil {
				return domain.RepositoryMerge{}, fmt.Errorf("restore transferred alias: %w", err)
			}
		}
	}

	// Remove copied presences from target.
	for _, mid := range merge.CopiedPresences {
		_, _ = r.q(ctx).Exec(ctx, `
			DELETE FROM repository_presences
			WHERE repository_id = $1 AND machine_id = $2`,
			merge.TargetRepositoryID, mid,
		)
	}

	// Restore source repository (including its original canonical key and display name if released).
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET canonical_key = $1, display_name = $2,
		    merged_into_id = NULL, merged_at = NULL, merged_by = NULL, updated_at = $3
		WHERE id = $4`,
		restoredKey, restoredName, now.UTC(), sourceID,
	); err != nil {
		if isUniqueViolation(err) {
			return domain.RepositoryMerge{}, fmt.Errorf("restore merged repository: %w", domain.ErrConflict)
		}
		return domain.RepositoryMerge{}, fmt.Errorf("restore merged repository: %w", err)
	}

	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_merges SET reverted_at = $1, reverted_by = $2 WHERE id = $3`,
		now.UTC(), revertedBy, merge.ID,
	); err != nil {
		return domain.RepositoryMerge{}, fmt.Errorf("mark merge reverted: %w", err)
	}

	t := now.UTC()
	merge.RevertedAt = &t
	merge.RevertedBy = revertedBy
	return merge, nil
}

// -- Collector drifts --------------------------------------------------------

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

func (r *ProjectsRepo) ListThreadSheetVisibility(ctx context.Context, threadID int64) (map[int64]domain.ThreadSheetVisibility, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT id, thread_id, repository_id, owner_user_id, state, decided_at, decided_by
		FROM thread_sheet_visibility WHERE thread_id = $1`,
		threadID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]domain.ThreadSheetVisibility)
	for rows.Next() {
		var v domain.ThreadSheetVisibility
		if err := rows.Scan(&v.ID, &v.ThreadID, &v.RepositoryID, &v.OwnerUserID, &v.State, &v.DecidedAt, &v.DecidedBy); err != nil {
			return nil, err
		}
		out[v.RepositoryID] = v
	}
	return out, rows.Err()
}

func (r *ProjectsRepo) UpsertThreadSheetVisibility(ctx context.Context, v domain.ThreadSheetVisibility) (domain.ThreadSheetVisibility, error) {
	var out domain.ThreadSheetVisibility
	err := r.q(ctx).QueryRow(ctx, `
		INSERT INTO thread_sheet_visibility (thread_id, repository_id, owner_user_id, state, decided_at, decided_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (thread_id, repository_id) DO UPDATE
		SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
		RETURNING id, thread_id, repository_id, owner_user_id, state, decided_at, decided_by`,
		v.ThreadID, v.RepositoryID, v.OwnerUserID, v.State, v.DecidedAt.UTC(), v.DecidedBy,
	).Scan(&out.ID, &out.ThreadID, &out.RepositoryID, &out.OwnerUserID, &out.State, &out.DecidedAt, &out.DecidedBy)
	return out, err
}

// -- Published services ------------------------------------------------------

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

func (r *ProjectsRepo) ResolveOpenAlertsForRepo(ctx context.Context, repoID int64, resolvedBy, resolution string, kinds []string, now time.Time) (int, error) {
	tag, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_alerts
		SET resolved_at = $1, resolved_by = $2, resolution = $3
		WHERE repository_id = $4 AND resolved_at IS NULL
		  AND (COALESCE(cardinality($5::text[]), 0) = 0 OR kind = ANY($5::text[]))`,
		now.UTC(), resolvedBy, resolution, repoID, kinds)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (r *ProjectsRepo) HasDisputeAlertFor(ctx context.Context, repoID int64, disputeAt time.Time) (bool, error) {
	var ok bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM repository_alerts
		WHERE repository_id = $1 AND kind = 'dispute_unanswered' AND dispute_at = $2)`,
		repoID, disputeAt.UTC()).Scan(&ok)
	return ok, err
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
