package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// EnsureDefaultSpace guarantees the user has a default space and returns it.
func (r *ProjectsRepo) EnsureDefaultSpace(ctx context.Context, ownerUserID int64, now time.Time) (domain.Space, error) {
	ts := now.UTC()
	if _, err := r.q(ctx).Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default, created_at, updated_at)
		SELECT $1, $2, 'Défaut', TRUE, $3, $3
		WHERE NOT EXISTS (
			SELECT 1 FROM spaces WHERE owner_user_id = $1 AND is_default
		)
		ON CONFLICT (owner_user_id, key) DO NOTHING
	`, ownerUserID, domain.SpaceKeyDefault, ts); err != nil {
		return domain.Space{}, fmt.Errorf("ensure default space: %w", err)
	}
	var sp domain.Space
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, owner_user_id, key, label, is_default, created_at, updated_at
		FROM spaces
		WHERE owner_user_id = $1 AND is_default
		LIMIT 1
	`, ownerUserID).Scan(
		&sp.ID, &sp.OwnerUserID, &sp.Key, &sp.Label, &sp.IsDefault, &sp.CreatedAt, &sp.UpdatedAt,
	)
	if err != nil {
		return domain.Space{}, fmt.Errorf("load default space: %w", err)
	}
	return sp, nil
}

// ListSpaces returns all spaces owned by ownerUserID with their active project
// counts, default space first followed by alphabetical label order.
func (r *ProjectsRepo) ListSpaces(ctx context.Context, ownerUserID int64) ([]domain.Space, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT s.id, s.owner_user_id, s.key, s.label, s.is_default,
		       COUNT(rs.repository_id) FILTER (WHERE r.merged_into_id IS NULL) AS project_count,
		       s.created_at, s.updated_at
		FROM spaces s
		LEFT JOIN repository_spaces rs ON rs.space_id = s.id
		LEFT JOIN repositories r ON r.id = rs.repository_id
		WHERE s.owner_user_id = $1
		GROUP BY s.id
		ORDER BY s.is_default DESC, lower(s.label) ASC, s.key ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list spaces: %w", err)
	}
	defer rows.Close()
	out := []domain.Space{}
	for rows.Next() {
		var sp domain.Space
		if err := rows.Scan(
			&sp.ID, &sp.OwnerUserID, &sp.Key, &sp.Label, &sp.IsDefault,
			&sp.ProjectCount, &sp.CreatedAt, &sp.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan space: %w", err)
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// GetSpaceByKey loads a single space owned by ownerUserID.
func (r *ProjectsRepo) GetSpaceByKey(ctx context.Context, ownerUserID int64, key string) (domain.Space, error) {
	var sp domain.Space
	err := r.q(ctx).QueryRow(ctx, `
		SELECT s.id, s.owner_user_id, s.key, s.label, s.is_default,
		       COUNT(rs.repository_id) FILTER (WHERE r.merged_into_id IS NULL) AS project_count,
		       s.created_at, s.updated_at
		FROM spaces s
		LEFT JOIN repository_spaces rs ON rs.space_id = s.id
		LEFT JOIN repositories r ON r.id = rs.repository_id
		WHERE s.owner_user_id = $1 AND s.key = $2
		GROUP BY s.id
	`, ownerUserID, key).Scan(
		&sp.ID, &sp.OwnerUserID, &sp.Key, &sp.Label, &sp.IsDefault,
		&sp.ProjectCount, &sp.CreatedAt, &sp.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Space{}, domain.ErrNotFound
		}
		return domain.Space{}, fmt.Errorf("get space %q: %w", key, err)
	}
	return sp, nil
}

// CreateSpace inserts a new space for ownerUserID.
func (r *ProjectsRepo) CreateSpace(ctx context.Context, ownerUserID int64, key, label string, isDefault bool, now time.Time) (domain.Space, error) {
	ts := now.UTC()
	var sp domain.Space
	err := r.q(ctx).QueryRow(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		RETURNING id, owner_user_id, key, label, is_default, created_at, updated_at
	`, ownerUserID, key, label, isDefault, ts).Scan(
		&sp.ID, &sp.OwnerUserID, &sp.Key, &sp.Label, &sp.IsDefault, &sp.CreatedAt, &sp.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Space{}, fmt.Errorf("create space %q: %w", key, domain.ErrConflict)
		}
		return domain.Space{}, fmt.Errorf("create space %q: %w", key, err)
	}
	return sp, nil
}

// RenameSpace updates a space's label while keeping its key immutable.
func (r *ProjectsRepo) RenameSpace(ctx context.Context, ownerUserID int64, key, label string, now time.Time) (domain.Space, error) {
	tag, err := r.q(ctx).Exec(ctx, `
		UPDATE spaces
		SET label = $1, updated_at = $2
		WHERE owner_user_id = $3 AND key = $4
	`, label, now.UTC(), ownerUserID, key)
	if err != nil {
		return domain.Space{}, fmt.Errorf("rename space %q: %w", key, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Space{}, domain.ErrNotFound
	}
	return r.GetSpaceByKey(ctx, ownerUserID, key)
}

// ListSpaceProjects returns active (non-merged) projects belonging to spaceID.
func (r *ProjectsRepo) ListSpaceProjects(ctx context.Context, ownerUserID, spaceID int64) ([]domain.ProjectSpaceRef, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT r.id, r.display_name
		FROM repository_spaces rs
		JOIN repositories r ON r.id = rs.repository_id
		WHERE rs.space_id = $1 AND r.owner_user_id = $2 AND r.merged_into_id IS NULL
		ORDER BY r.display_name ASC, r.id ASC
	`, spaceID, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list projects for space %d: %w", spaceID, err)
	}
	defer rows.Close()
	out := []domain.ProjectSpaceRef{}
	for rows.Next() {
		var ref domain.ProjectSpaceRef
		if err := rows.Scan(&ref.ID, &ref.DisplayName); err != nil {
			return nil, fmt.Errorf("scan space project: %w", err)
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// DeleteSpaceAndReassignOrphans deletes spaceID (cascading its repository_spaces
// memberships) and attaches any project left without any space (and with
// all_spaces = FALSE) to defaultSpaceID.
func (r *ProjectsRepo) DeleteSpaceAndReassignOrphans(ctx context.Context, ownerUserID, spaceID, defaultSpaceID int64, now time.Time) error {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT r.id
		FROM repository_spaces rs
		JOIN repositories r ON r.id = rs.repository_id
		WHERE rs.space_id = $1
		  AND r.owner_user_id = $2
		  AND r.all_spaces = FALSE
		  AND NOT EXISTS (
		      SELECT 1
		      FROM repository_spaces other
		      WHERE other.repository_id = r.id
		        AND other.space_id <> $1
		  )
	`, spaceID, ownerUserID)
	if err != nil {
		return fmt.Errorf("find orphan projects for space %d: %w", spaceID, err)
	}
	var orphanIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan orphan project: %w", err)
		}
		orphanIDs = append(orphanIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	tag, err := r.q(ctx).Exec(ctx, `
		DELETE FROM spaces
		WHERE id = $1 AND owner_user_id = $2 AND is_default = FALSE
	`, spaceID, ownerUserID)
	if err != nil {
		return fmt.Errorf("delete space %d: %w", spaceID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}

	if len(orphanIDs) > 0 {
		if _, err := r.q(ctx).Exec(ctx, `
			INSERT INTO repository_spaces (repository_id, space_id)
			SELECT unnest($1::bigint[]), $2
			ON CONFLICT (repository_id, space_id) DO NOTHING
		`, orphanIDs, defaultSpaceID); err != nil {
			return fmt.Errorf("reassign orphan projects to default space: %w", err)
		}
		if _, err := r.q(ctx).Exec(ctx, `
			UPDATE repositories
			SET updated_at = $1
			WHERE id = ANY($2::bigint[]) AND owner_user_id = $3
		`, now.UTC(), orphanIDs, ownerUserID); err != nil {
			return fmt.Errorf("touch reassigned orphan repositories: %w", err)
		}
	}
	return nil
}

// UpdateRepositorySpaces replaces a repository's space memberships and all_spaces flag.
// Every key in spaceKeys must belong to ownerUserID; otherwise a 422 invalid_field refusal is returned.
func (r *ProjectsRepo) UpdateRepositorySpaces(ctx context.Context, ownerUserID, repoID int64, spaceKeys []string, allSpaces bool, now time.Time) error {
	spaceIDs := make([]int64, 0, len(spaceKeys))
	if len(spaceKeys) > 0 {
		rows, err := r.q(ctx).Query(ctx, `
			SELECT key, id
			FROM spaces
			WHERE owner_user_id = $1 AND key = ANY($2::text[])
		`, ownerUserID, spaceKeys)
		if err != nil {
			return fmt.Errorf("resolve spaces for repository %d: %w", repoID, err)
		}
		found := make(map[string]int64, len(spaceKeys))
		for rows.Next() {
			var k string
			var id int64
			if err := rows.Scan(&k, &id); err != nil {
				rows.Close()
				return fmt.Errorf("scan resolved space: %w", err)
			}
			found[k] = id
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		var unknown []string
		for _, k := range spaceKeys {
			id, ok := found[k]
			if !ok {
				unknown = append(unknown, k)
				continue
			}
			spaceIDs = append(spaceIDs, id)
		}
		if len(unknown) > 0 {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Unknown space key(s): %s.", strings.Join(unknown, ", ")),
				"Use keys returned by GET /api/v3/ui/spaces.",
				apiv3.FieldProblem{Name: "spaces", Problem: "contains unknown space key"},
			)
		}
	}

	if _, err := r.q(ctx).Exec(ctx, `
		DELETE FROM repository_spaces WHERE repository_id = $1
	`, repoID); err != nil {
		return fmt.Errorf("clear repository spaces: %w", err)
	}
	if len(spaceIDs) > 0 {
		if _, err := r.q(ctx).Exec(ctx, `
			INSERT INTO repository_spaces (repository_id, space_id)
			SELECT $1, unnest($2::bigint[])
			ON CONFLICT (repository_id, space_id) DO NOTHING
		`, repoID, spaceIDs); err != nil {
			return fmt.Errorf("insert repository spaces: %w", err)
		}
	}
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repositories
		SET all_spaces = $1, updated_at = $2
		WHERE id = $3 AND owner_user_id = $4
	`, allSpaces, now.UTC(), repoID, ownerUserID); err != nil {
		return fmt.Errorf("update repository all_spaces: %w", err)
	}
	return nil
}

// SpaceKeyExists reports whether ownerUserID owns a space with the given key.
func (r *ProjectsRepo) SpaceKeyExists(ctx context.Context, ownerUserID int64, key string) (bool, error) {
	var exists bool
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM spaces WHERE owner_user_id = $1 AND key = $2)
	`, ownerUserID, key).Scan(&exists); err != nil {
		return false, fmt.Errorf("check space key %q: %w", key, err)
	}
	return exists, nil
}
