package postgres

// Session repository creation: local-key upgrades, auto-creation on
// arrival and presence upserts.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

func upgradeLocalRepositoryKey(
	ctx context.Context,
	q Querier,
	repoID, ownerUserID int64,
	newCanonicalKey, oldKey string,
	now time.Time,
) error {
	var conflictID int64
	err := q.QueryRow(ctx, `
		SELECT id FROM repositories
		WHERE owner_user_id = $1 AND lower(canonical_key) = lower($2) AND id <> $3
		LIMIT 1
	`, ownerUserID, newCanonicalKey, repoID).Scan(&conflictID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check canonical key conflict before upgrade: %w", err)
	}

	err = q.QueryRow(ctx, `
		SELECT id FROM repository_key_aliases
		WHERE owner_user_id = $1 AND lower(alias_key) = lower($2) AND repository_id <> $3
		LIMIT 1
	`, ownerUserID, newCanonicalKey, repoID).Scan(&conflictID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check key alias conflict before upgrade: %w", err)
	}

	if _, err := q.Exec(ctx, `
		UPDATE repositories SET canonical_key = $1, updated_at = $2 WHERE id = $3
	`, newCanonicalKey, now.UTC(), repoID); err != nil {
		return fmt.Errorf("upgrade local canonical key for repository %d: %w", repoID, err)
	}

	if oldKey != "" && !strings.EqualFold(oldKey, newCanonicalKey) {
		if _, err := q.Exec(ctx, `
			INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (owner_user_id, alias_key) DO NOTHING
		`, ownerUserID, repoID, oldKey, now.UTC()); err != nil {
			return fmt.Errorf("record previous local key alias for repository %d: %w", repoID, err)
		}
	}
	return nil
}

func autoCreateRepositoryOnArrival(
	ctx context.Context,
	q Querier,
	ownerUserID int64,
	normRemote, repoSlug string,
	now time.Time,
) (int64, bool, error) {
	canonicalKey := domain.TruncateRunes(normRemote, domain.ProjectCanonicalKeyMax)
	if canonicalKey == "" {
		return 0, false, nil
	}

	rows, err := q.Query(ctx, `SELECT display_name FROM repositories WHERE owner_user_id = $1`, ownerUserID)
	if err != nil {
		return 0, false, fmt.Errorf("list repository display names for owner %d: %w", ownerUserID, err)
	}
	var existingNames []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return 0, false, fmt.Errorf("scan repository display name: %w", err)
		}
		existingNames = append(existingNames, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}

	for attempt := 0; attempt < 5; attempt++ {
		displayName := suggestRepositoryDisplayName(repoSlug, canonicalKey, existingNames)
		var id int64
		err := q.QueryRow(ctx, `
			INSERT INTO repositories (
				owner_user_id, canonical_key, display_name, status, current_version, created_at, updated_at
			)
			VALUES ($1, $2, $3, 'active', 0, $4, $4)
			ON CONFLICT DO NOTHING
			RETURNING id
		`, ownerUserID, canonicalKey, displayName, now.UTC()).Scan(&id)
		if err == nil {
			return id, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, false, fmt.Errorf("auto-create repository %q: %w", canonicalKey, err)
		}

		// Conflict occurred: either a concurrent arrival created the same canonical key
		// or another repository claimed the chosen display name.
		existingID, _, found, findErr := findRepositoryByKey(ctx, q, ownerUserID, canonicalKey)
		if findErr != nil {
			return 0, false, findErr
		}
		if found {
			return existingID, true, nil
		}
		existingNames = append(existingNames, displayName)
	}
	return 0, false, nil
}

func suggestRepositoryDisplayName(repoSlug, canonicalKey string, existingNames []string) string {
	taken := make(map[string]struct{}, len(existingNames))
	for _, n := range existingNames {
		clean := strings.ToLower(strings.TrimSpace(n))
		if clean != "" {
			taken[clean] = struct{}{}
		}
	}

	candidates := make([]string, 0, 5)
	slug := strings.Trim(strings.TrimSpace(repoSlug), "/")
	if slug != "" && !strings.EqualFold(slug, "aucun") && !strings.EqualFold(slug, "none") {
		candidates = append(candidates, slug)
	}

	key := strings.TrimSpace(canonicalKey)
	if key != "" && !strings.HasPrefix(key, "local:") && strings.Contains(key, "/") {
		_, rest, _ := strings.Cut(key, "/")
		rest = strings.Trim(rest, "/")
		if rest != "" {
			parts := strings.Split(rest, "/")
			if len(parts) >= 2 {
				candidates = append(candidates, parts[len(parts)-2]+"/"+parts[len(parts)-1])
			}
			candidates = append(candidates, parts[len(parts)-1])
		}
		candidates = append(candidates, key)
	}

	if len(candidates) == 0 {
		candidates = append(candidates, "repository")
	}

	for _, cand := range candidates {
		clean := domain.TruncateRunes(cand, domain.ProjectDisplayNameMax)
		if clean == "" {
			continue
		}
		if _, exists := taken[strings.ToLower(clean)]; !exists {
			return clean
		}
	}

	base := domain.TruncateRunes(candidates[0], domain.ProjectDisplayNameMax-8)
	for idx := 2; ; idx++ {
		cand := fmt.Sprintf("%s-%d", base, idx)
		if _, exists := taken[strings.ToLower(cand)]; !exists {
			return cand
		}
	}
}

func ensurePresenceFromSession(
	ctx context.Context,
	q Querier,
	repositoryID, machineID int64,
	path string,
	now time.Time,
	by string,
) error {
	if _, err := q.Exec(ctx, `
		INSERT INTO repository_presences (
			repository_id, machine_id, path, role, archived_at, updated_at, updated_by
		)
		VALUES ($1, $2, $3, '', NULL, $4, $5)
		ON CONFLICT (repository_id, machine_id) DO UPDATE
		SET path = EXCLUDED.path,
		    archived_at = NULL,
		    updated_at = EXCLUDED.updated_at,
		    updated_by = EXCLUDED.updated_by
	`, repositoryID, machineID, path, now.UTC(), by); err != nil {
		return fmt.Errorf("upsert repository presence for repo %d machine %d: %w", repositoryID, machineID, err)
	}
	return nil
}
