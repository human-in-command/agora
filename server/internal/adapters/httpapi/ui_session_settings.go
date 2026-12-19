package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUISetSessionRole(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	role := strings.TrimSpace(body.Role)
	if role == "" || len(role) > 60 || strings.ContainsAny(role, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Role must be a single line between 1 and 60 characters.", "Provide a valid role."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var code string
	err = rt.deps.DB.QueryRow(r.Context(), `
		UPDATE sessions s
		SET role = $1
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $2 AND s.agent_id = a.id AND m.owner_user_id = $3
		RETURNING s.code
	`, role, sessionID, actor.UserID).Scan(&code)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownSession, "Session not found.", "Verify session_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update session role %d: %w", sessionID, err))
		return
	}
	WriteJSON(w, http.StatusOK, uiSetSessionRoleResponse{ID: sessionID, SessionID: sessionID, Code: code, Role: role})
}

func (rt *Router) handleUISetSessionEffort(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reasoning string `json:"reasoning"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reasoning := strings.TrimSpace(body.Reasoning)
	if reasoning == "" || len(reasoning) > 40 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "reasoning must be between 1 and 40 characters.", "Provide a valid effort level."))
		return
	}
	if rt.deps.Orchestration == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("orchestration service not configured"))
		return
	}
	act, err := rt.deps.Orchestration.SetSessionEffort(r.Context(), actor, sessionID, reasoning)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, uiSetSessionEffortResponse{ID: act.ID, ActionID: act.ID, State: act.State, SessionID: sessionID, Reasoning: reasoning})
}
