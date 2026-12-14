package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

// AttachSessionToSpawnAction links a freshly started session to the spawn
// action that created it and records the golden source on the session row:
// the spawn action id, the level the launch asked for, and the tool account
// the action targeted. Read paths use these columns instead of re-deriving
// lineage and level from the action JSONB.
func (r *OrchestrationRepo) AttachSessionToSpawnAction(ctx context.Context, actionID, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var targetAccountID *int64
	var params []byte
	err := q.QueryRow(ctx, `
		UPDATE actions
		SET target_session_id = $2,
		    result = COALESCE(result, '{}'::jsonb) || jsonb_build_object('session_id', $2::bigint)
		WHERE id = $1
		  AND target_session_id IS NULL
		  AND (result IS NULL OR (result->>'session_id') IS NULL)
		RETURNING target_tool_account_id, parameters
	`, actionID, sessionID).Scan(&targetAccountID, &params)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("attach session %d to spawn action %d: %w", sessionID, actionID, err)
	}
	level := domain.ParseActionLaunchLevel(params)
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET spawn_action_id = $2,
		    requested_level = COALESCE(NULLIF($3, ''), requested_level),
		    tool_account_id = COALESCE(tool_account_id, $4)
		WHERE id = $1
	`, sessionID, actionID, level, targetAccountID); err != nil {
		return false, fmt.Errorf("record spawn golden source on session %d: %w", sessionID, err)
	}
	return true, nil
}
