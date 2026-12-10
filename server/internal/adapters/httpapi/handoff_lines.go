package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// shareHandoffLines leaves the whole handoff line to the owner of the handoff;
// every other reader only learns which session took over from which. It covers
// the lines already written.
func (rt *Router) shareHandoffLines(ctx context.Context, viewerUserID int64, items []map[string]any) {
	type line struct {
		item map[string]any
		data map[string]any
	}
	var lines []line
	var ids []int64
	for _, item := range items {
		data, ok := item["event_data"].(map[string]any)
		if !ok || item["kind"] != domain.MessageKindSystem || !domain.IsHandoffLine(data) {
			continue
		}
		lines = append(lines, line{item, data})
		if id := domain.HandoffLineID(data); id > 0 {
			ids = append(ids, id)
		}
	}
	if len(lines) == 0 {
		return
	}
	own := make(map[int64]bool, len(ids))
	if rt.deps.DB != nil && viewerUserID > 0 && len(ids) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT h.id
			FROM handoffs h
			JOIN agents a ON a.id = h.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE h.id = ANY($1::bigint[]) AND (h.owner_user_id = $2 OR m.owner_user_id = $2)
		`, ids, viewerUserID)
		if err == nil {
			for rows.Next() {
				var id int64
				if rows.Scan(&id) == nil {
					own[id] = true
				}
			}
			rows.Close()
		}
	}
	for _, l := range lines {
		if !own[domain.HandoffLineID(l.data)] {
			l.item["content"], l.item["event_data"] = domain.SharedHandoffLine(l.data)
		}
	}
}
