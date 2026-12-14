package httpapi

import (
	"net/http"
	"strings"
)

func (rt *Router) handleUIAddTeamMember(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Login string `json:"login"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	login, err := rt.deps.UI.AddTeamMember(r.Context(), actor.UserID, teamID, body.Login)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"team_id": teamID,
		"login":   login,
	})
}

func (rt *Router) handleUIRemoveTeamMember(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	loginParam := strings.TrimSpace(r.PathValue("login"))
	res, err := rt.deps.UI.RemoveTeamMember(r.Context(), actor.UserID, teamID, loginParam)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"team_id":      teamID,
		"login":        res.Login,
		"threads_left": res.ThreadsLeft,
	})
}

func (rt *Router) handleUILeaveOrganization(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.LeaveOrganization(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"organization_id": orgID,
		"login":           res.Login,
		"threads_left":    res.ThreadsLeft,
	})
}

func (rt *Router) handleUIRemoveOrgMember(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.RemoveOrgMember(r.Context(), actor.UserID, orgID, r.PathValue("login"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"organization_id": orgID,
		"login":           res.Login,
		"threads_left":    res.ThreadsLeft,
	})
}

func (rt *Router) handleUIDisableAccount(w http.ResponseWriter, r *http.Request) {
	rt.handleUISetAccountState(w, r, "suspended")
}

func (rt *Router) handleUIEnableAccount(w http.ResponseWriter, r *http.Request) {
	rt.handleUISetAccountState(w, r, "active")
}

func (rt *Router) handleUISetAccountState(w http.ResponseWriter, r *http.Request, targetState string) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	login, err := rt.deps.UI.SetOrgAccountState(r.Context(), actor.UserID, orgID, r.PathValue("login"), targetState)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"login": login,
		"state": targetState,
	})
}
