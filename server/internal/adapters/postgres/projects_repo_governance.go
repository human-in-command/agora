package postgres

// ProjectsRepo governance: alerts and repository merge/unmerge.

import (
	"agora/server/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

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

// transferMergeAliases moves the source's key aliases to the target and registers the
// source's canonical key as a target alias.
func (r *ProjectsRepo) transferMergeAliases(ctx context.Context, ownerUserID, targetID, sourceID int64, canonicalKey string, now time.Time) error {
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE repository_key_aliases SET repository_id = $1 WHERE repository_id = $2`,
		targetID, sourceID,
	); err != nil {
		return fmt.Errorf("transfer aliases: %w", err)
	}
	if _, err := r.q(ctx).Exec(ctx, `
		INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (owner_user_id, alias_key) DO NOTHING`,
		ownerUserID, targetID, canonicalKey, now.UTC(),
	); err != nil {
		return fmt.Errorf("insert canonical alias: %w", err)
	}
	return nil
}

// copyMergePresences copies the source's presences onto the machines the target does
// not already cover, returning the copied machine ids.
func (r *ProjectsRepo) copyMergePresences(ctx context.Context, targetID, sourceID int64, mergedBy string, now time.Time) ([]int64, error) {
	srcPresences, err := r.ListPresencesForRepo(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	targetPresences, err := r.ListPresencesForRepo(ctx, targetID)
	if err != nil {
		return nil, err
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
			return nil, fmt.Errorf("copy presence: %w", err)
		}
		copied = append(copied, sp.MachineID)
	}
	return copied, nil
}

// mergeRepositorySpacesAndMarks merges the source's spaces, all_spaces flag and project
// marks onto the surviving target.
func (r *ProjectsRepo) mergeRepositorySpacesAndMarks(ctx context.Context, target, src domain.Repository, targetID, sourceID int64, mergedSpaces domain.SpaceSet, now time.Time) error {
	if _, err := r.q(ctx).Exec(ctx, `
		INSERT INTO repository_spaces (repository_id, space_id)
		SELECT $1, space_id FROM repository_spaces WHERE repository_id = $2
		ON CONFLICT (repository_id, space_id) DO NOTHING`,
		targetID, sourceID,
	); err != nil {
		return fmt.Errorf("merge repository spaces: %w", err)
	}
	if mergedSpaces.AllSpaces && !target.AllSpaces {
		if _, err := r.q(ctx).Exec(ctx, `
			UPDATE repositories
			SET all_spaces = TRUE, updated_at = $1
			WHERE id = $2`,
			now.UTC(), targetID,
		); err != nil {
			return fmt.Errorf("merge repository all_spaces: %w", err)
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
			return fmt.Errorf("merge project marks: %w", err)
		}
	}
	return nil
}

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

	if err := r.transferMergeAliases(ctx, ownerUserID, targetID, sourceID, src.CanonicalKey, now); err != nil {
		return domain.RepositoryMerge{}, err
	}

	// Copy presences from source to target where target lacks that machine.
	copied, err := r.copyMergePresences(ctx, targetID, sourceID, mergedBy, now)
	if err != nil {
		return domain.RepositoryMerge{}, err
	}

	// Merge spaces and all_spaces onto the surviving target repository so absorbing
	// a classified repository never drops its spaces or all_spaces visibility.
	mergedSpaces := domain.MergeSpaceSets(
		domain.SpaceSet{Keys: target.Spaces, AllSpaces: target.AllSpaces},
		domain.SpaceSet{Keys: src.Spaces, AllSpaces: src.AllSpaces},
	)
	if err := r.mergeRepositorySpacesAndMarks(ctx, target, src, targetID, sourceID, mergedSpaces, now); err != nil {
		return domain.RepositoryMerge{}, err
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

// checkUnmergeConflicts refuses an unmerge when another repository occupies the
// canonical key or display name released by the merge.
func (r *ProjectsRepo) checkUnmergeConflicts(ctx context.Context, ownerUserID, sourceID int64, restoredKey, restoredName string, keyReleased, nameReleased bool) error {
	if keyReleased {
		var conflictID int64
		err := r.q(ctx).QueryRow(ctx, `
			SELECT id FROM repositories
			WHERE owner_user_id = $1 AND id <> $2 AND lower(canonical_key) = lower($3)
			LIMIT 1`,
			ownerUserID, sourceID, restoredKey,
		).Scan(&conflictID)
		if err == nil {
			return fmt.Errorf("unmerge canonical key conflict: %w", domain.ErrConflict)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check unmerge canonical key conflict: %w", err)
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
			return fmt.Errorf("unmerge display name conflict: %w", domain.ErrConflict)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check unmerge display name conflict: %w", err)
		}
	}
	return nil
}

// restoreMergeAliases moves the transferred aliases back to the source, deleting the
// one that mirrors the restored canonical key.
func (r *ProjectsRepo) restoreMergeAliases(ctx context.Context, sourceID, targetID int64, aliases []string, restoredKey string) error {
	for _, a := range aliases {
		if strings.EqualFold(a, restoredKey) {
			if _, err := r.q(ctx).Exec(ctx, `
				DELETE FROM repository_key_aliases
				WHERE repository_id = $1 AND lower(alias_key) = lower($2)`,
				targetID, a,
			); err != nil {
				return fmt.Errorf("delete restored canonical key alias: %w", err)
			}
		} else {
			if _, err := r.q(ctx).Exec(ctx, `
				UPDATE repository_key_aliases SET repository_id = $1
				WHERE repository_id = $2 AND lower(alias_key) = lower($3)`,
				sourceID, targetID, a,
			); err != nil {
				return fmt.Errorf("restore transferred alias: %w", err)
			}
		}
	}
	return nil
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
	if err := r.checkUnmergeConflicts(ctx, ownerUserID, sourceID, restoredKey, restoredName, keyReleased, nameReleased); err != nil {
		return domain.RepositoryMerge{}, err
	}

	// Remove source's canonical key alias from target and move remaining transferred aliases back.
	if err := r.restoreMergeAliases(ctx, sourceID, merge.TargetRepositoryID, merge.TransferredAliases, restoredKey); err != nil {
		return domain.RepositoryMerge{}, err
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
