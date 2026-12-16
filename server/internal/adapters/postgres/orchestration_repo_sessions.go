package postgres

// OrchestrationRepo sessions: liaison and team participation, lineage, termination
// state, thread removal and user level overrides.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (r *OrchestrationRepo) IsLiaisonSession(ctx context.Context, sessionID int64) (bool, error) {
	if sessionID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM availabilities WHERE liaison_session_id = $1
		)
	`, sessionID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check liaison session %d: %w", sessionID, err)
	}
	return exists, nil
}

// TakesPartInTeamThread says whether the session is in an open team thread.
func (r *OrchestrationRepo) TakesPartInTeamThread(ctx context.Context, sessionID int64) (bool, error) {
	if sessionID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM thread_participants tp
			JOIN threads t ON t.id = tp.thread_id
			JOIN sessions me ON me.id = $1
			WHERE (tp.session_id = me.id OR (tp.session_id IS NULL AND tp.agent_id = me.agent_id))
			  AND t.scope = 'team'
			  AND t.state = 'open'
			  AND t.archived_at IS NULL
		)
	`, sessionID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check team threads of session %d: %w", sessionID, err)
	}
	return exists, nil
}

func (r *OrchestrationRepo) GetSessionLineage(ctx context.Context, sessionID int64) ([]int64, error) {
	if sessionID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, relaunch_of FROM sessions WHERE id = $1
			UNION
			SELECT s.id, s.relaunch_of FROM sessions s JOIN up u ON s.id = u.relaunch_of
		),
		root AS (
			SELECT id FROM up WHERE relaunch_of IS NULL
			UNION
			SELECT id FROM up WHERE id = $1
		),
		down AS (
			SELECT id, relaunch_of FROM sessions WHERE id IN (SELECT id FROM root)
			UNION
			SELECT s.id, s.relaunch_of FROM sessions s JOIN down d ON s.relaunch_of = d.id
		)
		SELECT DISTINCT id FROM down ORDER BY id ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("get session lineage %d: %w", sessionID, err)
	}
	defer rows.Close()
	out := make([]int64, 0, 2)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan lineage session id: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lineage session ids: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetSessionTerminationState(ctx context.Context, sessionID int64) (domain.SessionTerminationState, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		st      domain.SessionTerminationState
		blocked *string
	)
	err := q.QueryRow(ctx, `
		SELECT delivery_blocked, last_seen_at, ended_at
		FROM sessions
		WHERE id = $1
	`, sessionID).Scan(&blocked, &st.LastSeenAt, &st.EndedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SessionTerminationState{}, domain.ErrNotFound
		}
		return domain.SessionTerminationState{}, fmt.Errorf("get termination state for session %d: %w", sessionID, err)
	}
	if blocked != nil {
		st.DeliveryBlocked = *blocked
	}
	return st, nil
}

func (r *OrchestrationRepo) RemoveSessionFromOpenThreads(ctx context.Context, sessionID int64) error {
	if sessionID <= 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		DELETE FROM thread_participants tp
		USING threads t
		WHERE tp.thread_id = t.id
		  AND t.state = 'open'
		  AND tp.session_id = $1
		  AND NOT EXISTS (
		      SELECT 1 FROM handoffs h
		      WHERE h.session_id = tp.session_id
		        AND h.state = 'hibernated'
		  )
	`, sessionID); err != nil {
		return fmt.Errorf("remove session %d from open threads: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) ListUserLevelOverrides(ctx context.Context, ownerUserID int64) ([]domain.UserLevelOverride, error) {
	if ownerUserID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT owner_user_id, tool, provider, model_id, rank, updated_at
		FROM user_level_overrides
		WHERE owner_user_id = $1
		ORDER BY tool ASC, provider ASC, model_id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list user level overrides for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.UserLevelOverride, 0)
	for rows.Next() {
		var ov domain.UserLevelOverride
		if err := rows.Scan(&ov.OwnerUserID, &ov.Tool, &ov.Provider, &ov.ModelID, &ov.Rank, &ov.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan user level override: %w", err)
		}
		out = append(out, ov)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user level overrides: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ListUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.UserLevelOverride, error) {
	out := make(map[int64][]domain.UserLevelOverride)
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
		SELECT owner_user_id, tool, provider, model_id, rank, updated_at
		FROM user_level_overrides
		WHERE owner_user_id = ANY($1::bigint[])
		ORDER BY owner_user_id ASC, tool ASC, provider ASC, model_id ASC
	`, uniq)
	if err != nil {
		return nil, fmt.Errorf("list user level overrides by owners: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var ov domain.UserLevelOverride
		if err := rows.Scan(&ov.OwnerUserID, &ov.Tool, &ov.Provider, &ov.ModelID, &ov.Rank, &ov.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan user level override: %w", err)
		}
		out[ov.OwnerUserID] = append(out[ov.OwnerUserID], ov)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user level overrides by owners: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) UpsertUserLevelOverrides(ctx context.Context, ownerUserID int64, overrides []domain.UserLevelOverride, resetKeys [][3]string, now time.Time) error {
	if ownerUserID <= 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	for _, key := range resetKeys {
		if _, err := q.Exec(ctx, `
			DELETE FROM user_level_overrides
			WHERE owner_user_id = $1 AND tool = $2 AND provider = $3 AND model_id = $4
		`, ownerUserID, key[0], key[1], key[2]); err != nil {
			return fmt.Errorf("delete user level override (%s, %s, %s): %w", key[0], key[1], key[2], err)
		}
	}
	for _, ov := range overrides {
		prov := strings.ToLower(strings.TrimSpace(ov.Provider))
		if _, err := q.Exec(ctx, `
			INSERT INTO user_level_overrides (owner_user_id, tool, provider, model_id, rank, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (owner_user_id, tool, provider, model_id) DO UPDATE
			SET rank = EXCLUDED.rank,
			    updated_at = EXCLUDED.updated_at
		`, ownerUserID, ov.Tool, prov, ov.ModelID, ov.Rank, now.UTC()); err != nil {
			return fmt.Errorf("upsert user level override (%s, %s, %s, %d): %w", ov.Tool, prov, ov.ModelID, ov.Rank, err)
		}
	}
	return nil
}
