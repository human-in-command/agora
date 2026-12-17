package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Per-level model choices storage (user_level_model_choices, #838). New small
// file: orchestration_repo_sessions.go stays under its line ceiling.

// ListUserLevelModelChoices returns the owner's per-level model choices, ordered.
func (r *OrchestrationRepo) ListUserLevelModelChoices(ctx context.Context, ownerUserID int64) ([]domain.LevelModelChoice, error) {
	if ownerUserID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tool, provider, level_rank, model_id, updated_at
		FROM user_level_model_choices
		WHERE owner_user_id = $1
		ORDER BY tool ASC, provider ASC, level_rank ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list user level model choices for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.LevelModelChoice, 0)
	for rows.Next() {
		var c domain.LevelModelChoice
		var updatedAt time.Time
		if err := rows.Scan(&c.Tool, &c.Provider, &c.LevelRank, &c.ModelID, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan user level model choice: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user level model choices: %w", err)
	}
	return out, nil
}

// UpsertUserLevelModelChoices writes the owner's per-level choices: resetKeys are
// deleted first ("restore"), then each choice is upserted — model_id '' stored as
// is means "no model at this level". Old user_level_overrides rows are untouched.
func (r *OrchestrationRepo) UpsertUserLevelModelChoices(ctx context.Context, ownerUserID int64, choices []domain.LevelModelChoice, resetKeys []ports.LevelChoiceKey, now time.Time) error {
	if ownerUserID <= 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	for _, key := range resetKeys {
		if _, err := q.Exec(ctx, `
			DELETE FROM user_level_model_choices
			WHERE owner_user_id = $1 AND tool = $2 AND provider = $3 AND level_rank = $4
		`, ownerUserID, key.Tool, strings.ToLower(strings.TrimSpace(key.Provider)), key.Rank); err != nil {
			return fmt.Errorf("delete user level model choice (%s, %s, %d): %w", key.Tool, key.Provider, key.Rank, err)
		}
	}
	for _, c := range choices {
		if _, err := q.Exec(ctx, `
			INSERT INTO user_level_model_choices (owner_user_id, tool, provider, level_rank, model_id, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (owner_user_id, tool, provider, level_rank) DO UPDATE
			SET model_id = EXCLUDED.model_id,
			    updated_at = EXCLUDED.updated_at
		`, ownerUserID, c.Tool, strings.ToLower(strings.TrimSpace(c.Provider)), c.LevelRank, strings.TrimSpace(c.ModelID), now.UTC()); err != nil {
			return fmt.Errorf("upsert user level model choice (%s, %s, %d, %q): %w", c.Tool, c.Provider, c.LevelRank, c.ModelID, err)
		}
	}
	return nil
}

// ListUserLevelModelChoicesByOwners returns per-level model choices per owner in
// one batch query (#838).
func (r *OrchestrationRepo) ListUserLevelModelChoicesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.LevelModelChoice, error) {
	out := make(map[int64][]domain.LevelModelChoice)
	if len(ownerUserIDs) == 0 {
		return out, nil
	}
	seen := make(map[int64]struct{}, len(ownerUserIDs))
	uniq := make([]int64, 0, len(ownerUserIDs))
	for _, id := range ownerUserIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT owner_user_id, tool, provider, level_rank, model_id, updated_at
		FROM user_level_model_choices
		WHERE owner_user_id = ANY($1::bigint[])
		ORDER BY owner_user_id ASC, tool ASC, provider ASC, level_rank ASC
	`, uniq)
	if err != nil {
		return nil, fmt.Errorf("list user level model choices by owners: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var ownerID int64
		var c domain.LevelModelChoice
		var updatedAt time.Time
		if err := rows.Scan(&ownerID, &c.Tool, &c.Provider, &c.LevelRank, &c.ModelID, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan user level model choice: %w", err)
		}
		out[ownerID] = append(out[ownerID], c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user level model choices by owners: %w", err)
	}
	return out, nil
}
