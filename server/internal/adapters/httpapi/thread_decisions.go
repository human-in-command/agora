package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (rt *Router) queryThreadDecisions(ctx context.Context, threadID int64, limit int) ([]map[string]any, int) {
	items, total, _ := rt.queryThreadDecisionsPage(ctx, threadID, 0, limit)
	return items, total
}

func (rt *Router) queryThreadDecisionsPage(ctx context.Context, threadID int64, afterID int64, limit int) ([]map[string]any, int, bool) {
	items := make([]map[string]any, 0)
	if rt.deps.DB == nil || threadID <= 0 {
		return items, 0, false
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var total int
	_ = rt.deps.DB.QueryRow(ctx, `SELECT COUNT(*) FROM decisions WHERE thread_id = $1`, threadID).Scan(&total)
	if total == 0 {
		return items, 0, false
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT d.id, d.thread_id, d.kind, d.text, d.said_by_human, d.message_id, d.created_at,
		       a.name, m.name, a.agent_type, COALESCE(s.code, ''),
		       sa.name, sm.name
		FROM decisions d
		LEFT JOIN agents a ON a.id = d.author_agent
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.session_id
		LEFT JOIN agents sa ON sa.id = d.said_by_agent
		LEFT JOIN machines sm ON sm.id = sa.machine_id
		WHERE d.thread_id = $1
		  AND ($2::bigint = 0 OR d.id > $2::bigint)
		ORDER BY d.id ASC
		LIMIT $3
	`, threadID, afterID, limit+1)
	if err != nil {
		return items, total, false
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, tid       int64
			kind, text    string
			saidByHuman   bool
			messageID     *int64
			createdAt     time.Time
			authorName    *string
			authorMachine *string
			authorType    *string
			sessionCode   string
			saidByName    *string
			saidByMachine *string
		)
		if err := rows.Scan(
			&id, &tid, &kind, &text, &saidByHuman, &messageID, &createdAt,
			&authorName, &authorMachine, &authorType, &sessionCode,
			&saidByName, &saidByMachine,
		); err != nil {
			continue
		}
		var author any
		if authorName != nil && *authorName != "" {
			if authorMachine != nil && *authorMachine != "" {
				h := *authorName + "@" + *authorMachine
				if sessionCode != "" {
					h += "#" + sessionCode
				}
				author = h
			} else {
				author = *authorName
			}
		}
		var saidBy any
		if saidByName != nil && *saidByName != "" {
			sb := map[string]any{"name": *saidByName}
			if saidByMachine != nil && *saidByMachine != "" {
				sb["machine"] = *saidByMachine
				sb["handle"] = *saidByName + "@" + *saidByMachine
			}
			saidBy = sb
		}
		items = append(items, map[string]any{
			"id":            id,
			"thread_id":     tid,
			"kind":          kind,
			"text":          text,
			"said_by_human": saidByHuman,
			"author":        author,
			"said_by":       saidBy,
			"message_id":    messageID,
			"created_at":    createdAt.UTC().Format(time.RFC3339Nano),
		})
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, total, hasMore
}

func (rt *Router) handleListThreadDecisions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.deps.Messaging.GetThread(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit, err := parseOptionalInt(r.URL.Query().Get("limit"), "limit")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if limit <= 0 {
		limit = 200
	}
	rawCursor := strings.TrimSpace(r.URL.Query().Get("after"))
	if rawCursor == "" {
		rawCursor = strings.TrimSpace(r.URL.Query().Get("cursor"))
	}
	var afterID int64
	if rawCursor != "" {
		afterID, err = parsePositiveID(rawCursor, "after")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	items, total, hasMore := rt.queryThreadDecisionsPage(r.Context(), threadID, afterID, limit)
	var nextCursor any
	if hasMore && len(items) > 0 {
		if lastID, ok := items[len(items)-1]["id"].(int64); ok {
			nextCursor = strconv.FormatInt(lastID, 10)
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       total,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
	})
}
