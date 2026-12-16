package postgres

// ProjectsRepo sheets: version creation and listing, and thread sheet visibility.

import (
	"agora/server/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
)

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
