package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (rt *Router) handleUIAuthFactors(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, kind, label, data, created_at, last_used_at
			FROM auth_factors
			WHERE user_id = $1
			ORDER BY (kind = 'code') DESC, created_at ASC, id ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list auth factors: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id         int64
				kind       string
				label      *string
				rawData    []byte
				createdAt  time.Time
				lastUsedAt *time.Time
			)
			if err := rows.Scan(&id, &kind, &label, &rawData, &createdAt, &lastUsedAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan auth factor: %w", err))
				return
			}
			synced := false
			if kind == "passkey" && len(rawData) > 0 {
				var parsed map[string]any
				if json.Unmarshal(rawData, &parsed) == nil {
					if v, ok := parsed["backed_up"].(bool); ok {
						synced = v
					}
				}
			}
			item := map[string]any{
				"id":           id,
				"kind":         kind,
				"created_at":   createdAt.UTC().Format(time.RFC3339Nano),
				"last_used_at": formatTimePtr(lastUsedAt),
			}
			if kind == "passkey" {
				item["label"] = derefStrPtr(label)
				item["synced"] = synced
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate auth factors: %w", err))
			return
		}
	} else {
		items = append(items, map[string]any{
			"kind": "code",
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	passkeysAvail := rt.passkeysAvailable(r)
	domainVal := rt.effectivePasskeyRPID(r)
	if !passkeysAvail && strings.TrimSpace(rt.deps.PasskeyRPID) == "" {
		domainVal = ""
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":              items,
		"passkeys_available": passkeysAvail,
		"domain":             domainVal,
	})
}
