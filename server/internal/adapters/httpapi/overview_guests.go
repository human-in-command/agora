package httpapi

import (
	"context"
	"time"
)

// addGuestVolumes gives each guest of the overview (a code gateway agent) what a human
// carries: its non-system messages over the window in the thread its gateway opens
// (`messages`, `recent` since `recentCutoff`, and `threads: [{thread_id, messages}]`), so
// the Network view styles its line to the thread by activity, like any other participant's.
// A guest that has not written in the window keeps zero and no thread: a dotted member line.
func (rt *Router) addGuestVolumes(ctx context.Context, guests []map[string]any, windowStart, recentCutoff time.Time) {
	if rt.deps.DB == nil || len(guests) == 0 {
		return
	}
	agentIDs := make([]int64, 0, len(guests))
	threadIDs := make([]int64, 0, len(guests))
	for _, g := range guests {
		aid, okA := g["agent_id"].(int64)
		tid, okT := g["thread_id"].(int64)
		if okA && okT {
			agentIDs = append(agentIDs, aid)
			threadIDs = append(threadIDs, tid)
		}
	}
	if len(agentIDs) == 0 {
		return
	}
	type key struct{ agent, thread int64 }
	type volume struct{ count, recent int }
	vols := make(map[key]volume, len(agentIDs))
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT m.author_agent, m.thread_id,
		       COUNT(*),
		       COUNT(*) FILTER (WHERE m.created_at >= $4)
		FROM messages m
		JOIN unnest($1::bigint[], $2::bigint[]) AS g(agent_id, thread_id)
		  ON m.author_agent = g.agent_id AND m.thread_id = g.thread_id
		WHERE m.kind <> 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
		  AND m.created_at >= $3
		GROUP BY m.author_agent, m.thread_id
	`, agentIDs, threadIDs, windowStart, recentCutoff)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var k key
		var v volume
		if rows.Scan(&k.agent, &k.thread, &v.count, &v.recent) == nil {
			vols[k] = v
		}
	}
	for _, g := range guests {
		aid, _ := g["agent_id"].(int64)
		tid, _ := g["thread_id"].(int64)
		v, ok := vols[key{aid, tid}]
		if !ok || v.count == 0 {
			continue
		}
		g["messages"] = v.count
		g["recent"] = v.recent
		g["threads"] = []map[string]any{{"thread_id": tid, "messages": v.count}}
	}
}
