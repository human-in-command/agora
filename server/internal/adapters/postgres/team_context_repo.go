package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.TeamContextRepository = (*UIRepo)(nil)

// GetTeamContextSummary loads a team's identity and explicit work/personal context tags.
func (r *UIRepo) GetTeamContextSummary(ctx context.Context, teamID int64) (ports.TeamContextSummary, error) {
	var out ports.TeamContextSummary
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, organization_id, name, context_tags
		FROM teams
		WHERE id = $1
	`, teamID).Scan(&out.ID, &out.OrganizationID, &out.Name, &out.ContextTags)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.TeamContextSummary{}, domain.ErrNotFound
		}
		return ports.TeamContextSummary{}, fmt.Errorf("load team %d: %w", teamID, err)
	}
	if out.ContextTags == nil {
		out.ContextTags = []string{}
	}
	return out, nil
}

// UpdateTeamContextTags persists validated context tags on teamID and records an audit entry
// inside one transaction.
func (r *UIRepo) UpdateTeamContextTags(
	ctx context.Context,
	teamID int64,
	actorUserID int64,
	tags []string,
	now time.Time,
) (ports.TeamContextSummary, error) {
	if tags == nil {
		tags = []string{}
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ports.TeamContextSummary{}, fmt.Errorf("begin update team %d context tags tx: %w", teamID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var out ports.TeamContextSummary
	if err := tx.QueryRow(ctx, `
		UPDATE teams
		SET context_tags = $1
		WHERE id = $2
		RETURNING id, organization_id, name, context_tags
	`, tags, teamID).Scan(&out.ID, &out.OrganizationID, &out.Name, &out.ContextTags); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.TeamContextSummary{}, domain.ErrNotFound
		}
		return ports.TeamContextSummary{}, fmt.Errorf("update team %d context tags: %w", teamID, err)
	}
	if out.ContextTags == nil {
		out.ContextTags = []string{}
	}

	details, err := json.Marshal(map[string]any{
		"organization_id": out.OrganizationID,
		"name":            out.Name,
		"context_tags":    out.ContextTags,
	})
	if err != nil {
		return ports.TeamContextSummary{}, fmt.Errorf("marshal team %d context tags audit details: %w", teamID, err)
	}
	actorKind := "system"
	var actorPtr *int64
	if actorUserID > 0 {
		actorKind = "user"
		uid := actorUserID
		actorPtr = &uid
	}
	tid := out.ID
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (at, actor_kind, actor_user_id, action, object_type, object_id, details)
		VALUES ($1, $2, $3, 'team.context_tags', 'team', $4, $5)
	`, now, actorKind, actorPtr, &tid, details); err != nil {
		return ports.TeamContextSummary{}, fmt.Errorf("audit team %d context tags: %w", teamID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ports.TeamContextSummary{}, fmt.Errorf("commit team %d context tags tx: %w", teamID, err)
	}
	return out, nil
}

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

// ThreadTeamContextTags batch-loads the team context tags for every thread in threadIDs
// that belongs to a team.
func (r *UIRepo) ThreadTeamContextTags(ctx context.Context, threadIDs []int64) (map[int64][]string, error) {
	uniqueIDs := dedupePositiveIDs(threadIDs)
	out := make(map[int64][]string, len(uniqueIDs))
	if len(uniqueIDs) == 0 {
		return out, nil
	}
	rows, err := r.q(ctx).Query(ctx, `
		SELECT t.id, tm.context_tags
		FROM threads t
		JOIN teams tm ON tm.id = t.team_id
		WHERE t.id = ANY($1::bigint[])
		  AND t.team_id IS NOT NULL
	`, uniqueIDs)
	if err != nil {
		return nil, fmt.Errorf("load thread team context tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			tid  int64
			tags []string
		)
		if err := rows.Scan(&tid, &tags); err != nil {
			return nil, fmt.Errorf("scan thread team context tags: %w", err)
		}
		if len(tags) > 0 {
			out[tid] = tags
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread team context tags: %w", err)
	}
	return out, nil
}
