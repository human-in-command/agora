package httpapi

import (
	"fmt"
	"net/http"
	"time"
)

func (rt *Router) handleUIReconnects(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		if err := rt.ensureReconnectTable(r.Context()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, machine_id, tool, step, url, user_code, awaiting_code, message, created_at, expires_at
			FROM reconnect_streams
			WHERE owner_user_id = $1
			ORDER BY created_at DESC
			LIMIT 50
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list reconnects: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id, tool, step           string
				machineID                *int64
				urlStr, userCode, msgStr *string
				awaitingCode             bool
				createdAt, expiresAt     time.Time
			)
			if err := rows.Scan(&id, &machineID, &tool, &step, &urlStr, &userCode, &awaitingCode, &msgStr, &createdAt, &expiresAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan reconnect: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":            id,
				"machine_id":    machineID,
				"tool":          tool,
				"step":          step,
				"url":           derefStrPtr(urlStr),
				"user_code":     derefStrPtr(userCode),
				"awaiting_code": awaitingCode,
				"message":       derefStrPtr(msgStr),
				"created_at":    createdAt.UTC().Format(time.RFC3339Nano),
				"expires_at":    expiresAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate reconnects: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}
