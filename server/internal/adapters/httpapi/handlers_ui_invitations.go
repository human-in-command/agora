package httpapi

import (
	"net/http"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	interfaceHeaderName  = "X-Agora-Interface"
	interfaceHeaderValue = "1"
)

func requireInterfaceHeader(r *http.Request) error {
	if strings.TrimSpace(r.Header.Get(interfaceHeaderName)) != interfaceHeaderValue {
		return domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"This route requires the X-Agora-Interface: 1 header.",
			"Send the request from the web interface.",
		)
	}
	return nil
}

func (rt *Router) handleUIPreviewInvitation(w http.ResponseWriter, r *http.Request) {
	if err := requireInterfaceHeader(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.PreviewInvitation(r.Context(), body.Code)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"organization": res.OrganizationName,
		"role":         res.Role,
		"email":        res.Email,
		"display_name": res.DisplayName,
	})
}

func (rt *Router) handleUIAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if err := requireInterfaceHeader(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	var body struct {
		Code          string  `json:"code"`
		AsCurrentUser bool    `json:"as_current_user"`
		Login         *string `json:"login"`
		DisplayName   *string `json:"display_name"`
		Email         *string `json:"email"`
		PersonalCode  *string `json:"personal_code"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var currentUserID int64
	if body.AsCurrentUser {
		actor, _ := ActorFromContext(r.Context())
		if !actor.IsAuthenticated() && rt.deps.Auth != nil {
			if resolved, rErr := rt.deps.Auth.ResolveActor(r.Context(), extractCredentials(r)); rErr == nil {
				actor = resolved
			}
		}
		if actor.IsAuthenticated() && actor.Kind == domain.ActorOperator && actor.UserID > 0 {
			currentUserID = actor.UserID
		}
	}

	res, err := rt.deps.UI.AcceptInvitation(r.Context(), app.UIAcceptInvitationInput{
		Code:          body.Code,
		AsCurrentUser: body.AsCurrentUser,
		CurrentUserID: currentUserID,
		Login:         body.Login,
		DisplayName:   body.DisplayName,
		Email:         body.Email,
		PersonalCode:  body.PersonalCode,
		IsHTTPS:       isHTTPSRequest(r),
		ClientIP:      clientIP(r),
		UserAgent:     r.UserAgent(),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	resp := map[string]any{
		"user": map[string]any{
			"id":           res.UserID,
			"login":        res.Login,
			"display_name": res.DisplayName,
			"email":        res.Email,
		},
		"new_user": res.NewUser,
		"organization": map[string]any{
			"id":   res.OrganizationID,
			"name": res.OrganizationName,
			"role": res.Role,
		},
	}
	if res.NewUser {
		setInterfaceCookie(w, r, res.RawSessionToken, res.SessionExpiresAt)
		resp["authenticated"] = true
		resp["expires_in_s"] = res.SessionTTLSeconds
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleUIDecidePendingInvite(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the human owner of the agent can decide a pending invitation.",
			"Sign in to the web interface as the agent owner to approve or refuse.",
		))
		return
	}
	inviteID, err := parsePositiveID(r.PathValue("invite_id"), "invite_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Action    string `json:"action"`
		Direction string `json:"direction"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.DecidePendingInvite(r.Context(), actor, app.DecidePendingInviteInput{
		InviteID:  inviteID,
		Action:    strings.TrimSpace(body.Action),
		Direction: strings.TrimSpace(body.Direction),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := map[string]any{
		"ok":        true,
		"invite_id": res.Invite.ID,
		"thread_id": res.Invite.ThreadID,
		"state":     res.Invite.State,
		"action":    res.Action,
		"direction": res.Direction,
	}
	if res.Participant != nil {
		resp["participant"] = participantToJSON(*res.Participant)
	}
	WriteJSON(w, http.StatusOK, resp)
}
