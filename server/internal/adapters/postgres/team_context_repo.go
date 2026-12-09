package postgres

import (
	"context"
	"fmt"

	"agora/server/internal/ports"
)

var _ ports.TeamContextRepository = (*UIRepo)(nil)

// TeamContextTagsByIDs batch-loads explicit work/personal context tags for the given team IDs.
func (r *UIRepo) TeamContextTagsByIDs(ctx context.Context, teamIDs []int64) (map[int64][]string, error) {
	uniqueIDs := dedupePositiveIDs(teamIDs)
	out := make(map[int64][]string, len(uniqueIDs))
	if len(uniqueIDs) == 0 {
		return out, nil
	}
	rows, err := r.q(ctx).Query(ctx, `
		SELECT id, context_tags
		FROM teams
		WHERE id = ANY($1::bigint[])
	`, uniqueIDs)
	if err != nil {
		return nil, fmt.Errorf("load team context tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id   int64
			tags []string
		)
		if err := rows.Scan(&id, &tags); err != nil {
			return nil, fmt.Errorf("scan team context tags: %w", err)
		}
		if tags == nil {
			tags = []string{}
		}
		out[id] = tags
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team context tags: %w", err)
	}
	return out, nil
}
