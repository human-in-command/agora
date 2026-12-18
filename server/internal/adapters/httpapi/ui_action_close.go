package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUICloseAction(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	st := strings.TrimSpace(strings.ToLower(body.State))
	if st != "done" && st != "cancelled" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "state must be 'done' or 'cancelled'.", "Send {\"state\": \"done\"} or {\"state\": \"cancelled\"}."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var (
		actionType   string
		currentState string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.type, a.state
		FROM actions a
		JOIN sessions s ON s.id = a.target_session_id
		JOIN agents ag ON ag.id = s.agent_id
		JOIN machines m ON m.id = ag.machine_id
		WHERE a.id = $1 AND m.owner_user_id = $2
	`, actionID, actor.UserID).Scan(&actionType, &currentState)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Action not found.", "Verify action_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load action %d: %w", actionID, err))
		return
	}
	// Only manual compaction requests and permission cards may be closed through this UI endpoint.
	switch actionType {
	case domain.ActionTypeSessionCompact, "compact", domain.ActionTypeSessionPermission, "permission", domain.ActionTypePermissionWait:
	default:
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Action not found.", "Verify action_id."))
		return
	}
	if currentState == domain.ActionStateDone || currentState == domain.ActionStateCancelled ||
		currentState == domain.ActionStateFailed || currentState == domain.ActionStateRejected {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already closed.", "Refresh the view."))
		return
	}
	closedBy := strings.TrimSpace(actor.UserLogin)
	if closedBy == "" {
		closedBy = actor.Handle()
	}
	if closedBy == "" {
		closedBy = "operator"
	}
	if isPermissionWaitType(actionType) {
		// "Seen": the card leaves For You but stays open, with its command,
		// until the blockage ends; the thread keeps displaying it.
		tag, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE actions
			SET parameters = COALESCE(parameters, '{}'::jsonb)
			    || jsonb_build_object('vue', jsonb_build_object('par', $2::text, 'le', $3::text))
			WHERE id = $1 AND state = 'requested' AND NOT (COALESCE(parameters, '{}'::jsonb) ? 'vue')
		`, actionID, closedBy, now.Format(time.RFC3339Nano))
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark permission wait %d seen: %w", actionID, err))
			return
		}
		if tag.RowsAffected() == 0 {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already seen or closed.", "Refresh the view."))
			return
		}
		WriteJSON(w, http.StatusOK, uiCloseActionSeenResponse{ID: actionID, Type: actionType, State: domain.ActionStateRequested, Seen: true})
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE actions
		SET state = $1,
		    finished_at = $2,
		    result = COALESCE(result, '{}'::jsonb) || jsonb_build_object('by', $4::text)
		WHERE id = $3 AND state IN ('requested', 'in_progress')
	`, st, now, actionID, closedBy)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("close action %d: %w", actionID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already closed.", "Refresh the view."))
		return
	}
	WriteJSON(w, http.StatusOK, uiCloseActionResponse{ID: actionID, Type: actionType, State: st, FinishedAt: uiActionFinishedAt(now)})
}
