package httpapi

import (
	"net/http"
	"time"

	"agora/server/internal/app"
)

type orgCreatedJSON struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	DefaultTeamID int64  `json:"default_team_id"`
}

type orgRenamedJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type invitationCreatedJSON struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	Role      string `json:"role"`
	TeamID    *int64 `json:"team_id"`
	Label     any    `json:"label"`
	Email     any    `json:"email"`
	ExpiresAt string `json:"expires_at"`
}

type invitationRevokedJSON struct {
	ID        int64  `json:"id"`
	RevokedAt string `json:"revoked_at"`
}

type teamCreatedJSON struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	OrganizationID int64    `json:"organization_id"`
	ContextTags    []string `json:"context_tags"`
}

type teamDeletedJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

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
	WriteJSON(w, http.StatusCreated, orgCreatedJSON{
		ID:            res.ID,
		Name:          res.Name,
		DefaultTeamID: res.DefaultTeamID,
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
	WriteJSON(w, http.StatusOK, orgRenamedJSON{
		ID:   orgID,
		Name: name,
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
	WriteJSON(w, http.StatusCreated, invitationCreatedJSON{
		ID:        res.ID,
		Code:      res.Code,
		Role:      res.Role,
		TeamID:    res.TeamID,
		Label:     nullableStringPtr(res.Label),
		Email:     nullableStringPtr(res.Email),
		ExpiresAt: res.ExpiresAt.Format(time.RFC3339Nano),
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
	WriteJSON(w, http.StatusOK, invitationRevokedJSON{
		ID:        invID,
		RevokedAt: revokedAt.Format(time.RFC3339Nano),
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
	WriteJSON(w, http.StatusCreated, teamCreatedJSON{
		ID:             res.ID,
		Name:           res.Name,
		OrganizationID: res.OrganizationID,
		ContextTags:    []string{},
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
	WriteJSON(w, http.StatusOK, teamDeletedJSON{
		ID:      res.ID,
		Name:    res.Name,
		Deleted: true,
	})
}
