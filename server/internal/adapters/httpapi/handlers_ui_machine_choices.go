package httpapi

import (
	"fmt"
	"net/http"
	"time"
)

func (rt *Router) handleUIMachineChoices(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	choicesMap := make(map[string]map[string]map[string]string)
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT ic.id, m.name, ic.kind, ic.key, ic.state, ic.decided_at, ic.decided_by
			FROM inventory_choices ic
			JOIN machines m ON m.id = ic.machine_id
			WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
			ORDER BY m.name ASC, ic.kind ASC, ic.key ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list machine choices: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                                     int64
				machineName, kind, key, state, decided string
				decidedAt                              time.Time
			)
			if err := rows.Scan(&id, &machineName, &kind, &key, &state, &decidedAt, &decided); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan machine choice: %w", err))
				return
			}
			if choicesMap[machineName] == nil {
				choicesMap[machineName] = make(map[string]map[string]string)
			}
			if choicesMap[machineName][kind] == nil {
				choicesMap[machineName][kind] = make(map[string]string)
			}
			choicesMap[machineName][kind][key] = state
			items = append(items, map[string]any{
				"id":         id,
				"machine":    machineName,
				"kind":       kind,
				"key":        key,
				"state":      state,
				"decided_at": decidedAt.UTC().Format(time.RFC3339Nano),
				"decided_by": decided,
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate machine choices: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"choices": choicesMap,
		"items":   items,
		"count":   len(items),
	})
}
