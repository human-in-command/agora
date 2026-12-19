package httpapi

import (
	"context"
	"encoding/json"

	"agora/server/internal/domain"
)

func (rt *Router) insertThreadParitySystemMessage(ctx context.Context, th domain.ThreadSummary, content, event string, data map[string]any) int64 {
	if rt.deps.DB == nil {
		return 0
	}
	var dataJSON []byte
	if len(data) > 0 {
		dataJSON, _ = json.Marshal(data)
	}
	now := rt.deps.Clock.Now().UTC()
	var msgID int64
	err := rt.deps.DB.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, th.ID, th.OwnerUserID, th.TeamID, content, event, dataJSON, now).Scan(&msgID)
	if err != nil {
		return 0
	}
	_, _ = rt.deps.DB.Exec(ctx, `
		UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3
	`, msgID, now, th.ID)
	return msgID
}
