package httpapi

import (
	"net/http"
	"time"

	"agora/server/internal/app"
)

func (rt *Router) handleUICreateOrganization(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.CreateOrganization(r.Context(), actor.UserID, body.Name)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":              res.ID,
		"name":            res.Name,
		"default_team_id": res.DefaultTeamID,
	})
}

func (rt *Router) handleUIRenameOrganization(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name, err := rt.deps.UI.RenameOrganization(r.Context(), actor.UserID, orgID, body.Name)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":   orgID,
		"name": name,
	})
}

func (rt *Router) handleUICreateInvitation(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Role   string  `json:"role"`
		TeamID *int64  `json:"team_id"`
		Label  *string `json:"label"`
		Email  *string `json:"email"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.CreateInvitation(r.Context(), app.UICreateInvitationInput{
		ActorUserID: actor.UserID,
		OrgID:       orgID,
		Role:        body.Role,
		TeamID:      body.TeamID,
		Label:       body.Label,
		Email:       body.Email,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         res.ID,
		"code":       res.Code,
		"role":       res.Role,
		"team_id":    res.TeamID,
		"label":      nullableStringPtr(res.Label),
		"email":      nullableStringPtr(res.Email),
		"expires_at": res.ExpiresAt.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIRevokeInvitation(w http.ResponseWriter, r *http.Request) {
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
	invID, err := parsePositiveID(r.PathValue("invitation_id"), "invitation_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	revokedAt, err := rt.deps.UI.RevokeInvitation(r.Context(), actor.UserID, orgID, invID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         invID,
		"revoked_at": revokedAt.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUICreateTeam(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.CreateTeam(r.Context(), actor.UserID, orgID, body.Name)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":              res.ID,
		"name":            res.Name,
		"organization_id": res.OrganizationID,
		"context_tags":    []string{},
	})
}

func (rt *Router) handleUIDeleteTeam(w http.ResponseWriter, r *http.Request) {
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
	res, err := rt.deps.UI.DeleteTeam(r.Context(), actor.UserID, teamID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":      res.ID,
		"name":    res.Name,
		"deleted": true,
	})
}
