package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) registerUIOrgAndAvailabilityRoutes(mux *http.ServeMux) {
	// UI delete (archives) and permanent erase routes for documents, attachments, and messages.
	mux.HandleFunc("DELETE /api/v3/ui/threads/{thread_id}/documents/{document_id}", rt.handleArchiveDocument)
	mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/documents/{document_id}/erase", rt.handleUIEraseDocument)
	mux.HandleFunc("DELETE /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}", rt.handleArchiveAttachment)
	mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/erase", rt.handleUIEraseAttachment)
	mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/messages/{message_id}/erase", rt.handleUIEraseMessage)

	// UI availabilities, pending team invites, and team agents.
	mux.HandleFunc("POST /api/v3/ui/availabilities", rt.handleUICreateAvailability)
	mux.HandleFunc("PATCH /api/v3/ui/availabilities/{availability_id}", rt.handleUIPatchAvailability)
	mux.HandleFunc("DELETE /api/v3/ui/availabilities/{availability_id}", rt.handleUIDeleteAvailability)
	mux.HandleFunc("GET /api/v3/ui/availabilities/{availability_id}/activity", rt.handleUIAvailabilityActivity)
	mux.HandleFunc("POST /api/v3/ui/pending-invites/{invite_id}/decide", rt.handleUIDecidePendingInvite)
	mux.HandleFunc("GET /api/v3/ui/teams/{team_id}/agents", rt.handleUITeamAgents)

	// UI organizations, teams, memberships, accounts, and invitations.
	mux.HandleFunc("POST /api/v3/ui/organizations", rt.handleUICreateOrganization)
	mux.HandleFunc("PATCH /api/v3/ui/organizations/{org_id}", rt.handleUIRenameOrganization)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/invitations", rt.handleUICreateInvitation)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/invitations/{invitation_id}/revoke", rt.handleUIRevokeInvitation)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/teams", rt.handleUICreateTeam)
	mux.HandleFunc("DELETE /api/v3/ui/teams/{team_id}", rt.handleUIDeleteTeam)
	mux.HandleFunc("POST /api/v3/ui/teams/{team_id}/members", rt.handleUIAddTeamMember)
	mux.HandleFunc("DELETE /api/v3/ui/teams/{team_id}/members/{login}", rt.handleUIRemoveTeamMember)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/leave", rt.handleUILeaveOrganization)
	mux.HandleFunc("DELETE /api/v3/ui/organizations/{org_id}/members/{login}", rt.handleUIRemoveOrgMember)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/accounts/{login}/disable", rt.handleUIDisableAccount)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/accounts/{login}/enable", rt.handleUIEnableAccount)
	mux.HandleFunc("POST /api/v3/ui/invitations/preview", rt.handleUIPreviewInvitation)
	mux.HandleFunc("POST /api/v3/ui/invitations/accept", rt.handleUIAcceptInvitation)
}

func decodeJSONBody(r *http.Request, dst any) error {
	return DecodeJSON(nil, r, dst, 0)
}

func nullableStringPtr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func parseFlexibleSessionRef(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return ""
}

func (rt *Router) spawnAvailabilityLiaison(
	ctx context.Context,
	actor domain.Actor,
	availabilityID int64,
	prep *app.UILiaisonLaunchPrep,
) (app.LaunchSessionResult, error) {
	avID := availabilityID
	return rt.deps.Orchestration.LaunchSession(ctx, actor, app.LaunchSessionInput{
		Machine: prep.MachineName, Tool: prep.Tool, Model: prep.Model,
		Role: prep.Role, Brief: prep.Brief, Repo: prep.Repo, AvailabilityID: &avID,
	})
}

type availabilityWithLaunchJSON struct {
	Availability availabilityItemJSON `json:"availability"`
	Launch       any                  `json:"launch"`
}

type stopLiaisonJSON struct {
	SessionID int64  `json:"session_id"`
	Code      string `json:"code"`
	How       string `json:"how"`
}

type availabilityDeletedJSON struct {
	AvailabilityID int64            `json:"availability_id"`
	RevokedAt      string           `json:"revoked_at"`
	ThreadsLeft    []int64          `json:"threads_left"`
	StopLiaison    *stopLiaisonJSON `json:"stop_liaison"`
}

func (rt *Router) handleUICreateAvailability(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	var body struct {
		Agent     string          `json:"agent"`
		TeamID    int64           `json:"team_id"`
		Direction string          `json:"direction"`
		ExpiresAt *string         `json:"expires_at"`
		Liaison   string          `json:"liaison"`
		Session   json.RawMessage `json:"session"`
		Model     *string         `json:"model"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var modelStr string
	if body.Model != nil {
		modelStr = strings.TrimSpace(*body.Model)
	}
	res, err := rt.deps.UI.CreateAvailability(r.Context(), app.CreateAvailabilityInput{
		ActorUserID: actor.UserID, AgentRef: body.Agent, TeamID: body.TeamID,
		Direction: body.Direction, ExpiresAt: body.ExpiresAt, LiaisonMode: body.Liaison,
		SessionRef: parseFlexibleSessionRef(body.Session), Model: modelStr,
		OrchestrationEnabled: rt.deps.Orchestration != nil,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var launchPayload any
	if res.LaunchPrep != nil {
		launchRes, err := rt.spawnAvailabilityLiaison(r.Context(), actor, res.AvailabilityID, res.LaunchPrep)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		launchPayload = launchResultToJSON(launchRes)
	}
	view, err := rt.loadAvailabilityViewByID(r.Context(), actor.UserID, res.AvailabilityID, res.Now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, availabilityWithLaunchJSON{
		Availability: view,
		Launch:       launchPayload,
	})
}

func parsePatchAvailabilityInput(actorUserID, avID int64, rawBody map[string]json.RawMessage, orchEnabled bool) (app.PatchAvailabilityInput, error) {
	in := app.PatchAvailabilityInput{
		ActorUserID:          actorUserID,
		AvailabilityID:       avID,
		OrchestrationEnabled: orchEnabled,
	}
	if rawDir, ok := rawBody["direction"]; ok && string(rawDir) != "null" {
		var dirStr string
		if err := json.Unmarshal(rawDir, &dirStr); err != nil {
			return app.PatchAvailabilityInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "Direction must be a string.", "Provide listen, open, or both.")
		}
		in.HasDirection = true
		in.Direction = dirStr
	}
	if rawExp, ok := rawBody["expires_at"]; ok {
		in.HasExpiresAt = true
		if string(rawExp) != "null" {
			var expStr string
			if err := json.Unmarshal(rawExp, &expStr); err != nil {
				return app.PatchAvailabilityInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "expires_at must be a timestamp or null.", "Provide an RFC3339 timestamp or null.")
			}
			in.ExpiresAt = &expStr
		}
	}
	if rawLiaison, ok := rawBody["liaison"]; ok && string(rawLiaison) != "null" {
		var liaisonMode string
		if err := json.Unmarshal(rawLiaison, &liaisonMode); err != nil {
			return app.PatchAvailabilityInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "liaison must be a string.", "Choose launch or designate.")
		}
		in.HasLiaison = true
		in.LiaisonMode = liaisonMode
		in.SessionRef = parseFlexibleSessionRef(rawBody["session"])
		if rawModel, ok := rawBody["model"]; ok && string(rawModel) != "null" {
			var modelStr string
			_ = json.Unmarshal(rawModel, &modelStr)
			in.Model = strings.TrimSpace(modelStr)
		}
	}
	return in, nil
}

func (rt *Router) handleUIPatchAvailability(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	avID, err := parsePositiveID(r.PathValue("availability_id"), "availability_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var rawBody map[string]json.RawMessage
	if err := decodeJSONBody(r, &rawBody); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	in, err := parsePatchAvailabilityInput(actor.UserID, avID, rawBody, rt.deps.Orchestration != nil)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.PatchAvailability(r.Context(), in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var launchPayload any
	if res.LaunchPrep != nil {
		launchRes, err := rt.spawnAvailabilityLiaison(r.Context(), actor, res.AvailabilityID, res.LaunchPrep)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		launchPayload = launchResultToJSON(launchRes)
	}
	view, err := rt.loadAvailabilityViewByID(r.Context(), actor.UserID, res.AvailabilityID, res.Now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, availabilityWithLaunchJSON{
		Availability: view,
		Launch:       launchPayload,
	})
}

func (rt *Router) handleUIDeleteAvailability(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	avID, err := parsePositiveID(r.PathValue("availability_id"), "availability_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.RevokeAvailability(r.Context(), actor.UserID, avID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var stopLiaison *stopLiaisonJSON
	if res.StopLiaison != nil {
		stopLiaison = &stopLiaisonJSON{
			SessionID: res.StopLiaison.SessionID,
			Code:      res.StopLiaison.Code,
			How:       res.StopLiaison.How,
		}
	}
	WriteJSON(w, http.StatusOK, availabilityDeletedJSON{
		AvailabilityID: res.AvailabilityID,
		RevokedAt:      res.RevokedAt.Format(time.RFC3339Nano),
		ThreadsLeft:    res.ThreadsLeft,
		StopLiaison:    stopLiaison,
	})
}
