package httpapi

import (
	"fmt"
	"net/http"
	"time"
)

// machineChoiceItem is one persisted machine inventory decision.
type machineChoiceItem struct {
	DecidedAt string `json:"decided_at"`
	DecidedBy string `json:"decided_by"`
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	Machine   string `json:"machine"`
	State     string `json:"state"`
}

// machineChoicesResponse lists all persisted inventory decisions for the operator's machines.
type machineChoicesResponse struct {
	Choices map[string]map[string]map[string]string `json:"choices"`
	Count   int                                     `json:"count"`
	Items   []machineChoiceItem                     `json:"items"`
}

func (rt *Router) handleUIMachineChoices(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	choicesMap := make(map[string]map[string]map[string]string)
	items := make([]machineChoiceItem, 0)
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
		items = append(items, machineChoiceItem{
			DecidedAt: decidedAt.UTC().Format(time.RFC3339Nano),
			DecidedBy: decided,
			ID:        id,
			Key:       key,
			Kind:      kind,
			Machine:   machineName,
			State:     state,
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate machine choices: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, machineChoicesResponse{
		Choices: choicesMap,
		Count:   len(items),
		Items:   items,
	})
}
