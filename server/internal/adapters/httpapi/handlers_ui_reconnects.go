package httpapi

import (
	"fmt"
	"net/http"
	"time"
)

// uiReconnectItem is one reconnect stream in GET /api/v3/ui/reconnects.
// machine_id is null when not tied to a machine; message, url and user_code are
// "" when unset.
type uiReconnectItem struct {
	AwaitingCode bool   `json:"awaiting_code"`
	CreatedAt    string `json:"created_at"`
	ExpiresAt    string `json:"expires_at"`
	ID           string `json:"id"`
	MachineID    *int64 `json:"machine_id"`
	Message      string `json:"message"`
	Step         string `json:"step"`
	Tool         string `json:"tool"`
	URL          string `json:"url"`
	UserCode     string `json:"user_code"`
}

// uiReconnectsResponse is GET /api/v3/ui/reconnects. items is always [] (never
// null).
type uiReconnectsResponse struct {
	Count int               `json:"count"`
	Items []uiReconnectItem `json:"items"`
}

func (rt *Router) handleUIReconnects(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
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
	items := make([]uiReconnectItem, 0)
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
		items = append(items, uiReconnectItem{
			ID:           id,
			MachineID:    machineID,
			Tool:         tool,
			Step:         step,
			URL:          derefStrPtr(urlStr),
			UserCode:     derefStrPtr(userCode),
			AwaitingCode: awaitingCode,
			Message:      derefStrPtr(msgStr),
			CreatedAt:    createdAt.UTC().Format(time.RFC3339Nano),
			ExpiresAt:    expiresAt.UTC().Format(time.RFC3339Nano),
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate reconnects: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, uiReconnectsResponse{
		Items: items,
		Count: len(items),
	})
}
