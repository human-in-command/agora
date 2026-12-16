package httpapi

import (
	"context"
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

type availabilityItemJSON struct {
	ID        int64                    `json:"id"`
	Agent     availabilityAgentJSON    `json:"agent"`
	Team      availabilityTeamJSON     `json:"team"`
	Direction string                   `json:"direction"`
	ExpiresAt any                      `json:"expires_at"`
	Active    bool                     `json:"active"`
	GrantedAt string                   `json:"granted_at"`
	UpdatedAt any                      `json:"updated_at"`
	Liaison   *availabilityLiaisonJSON `json:"liaison"`
}

type availabilityLiaisonJSON struct {
	SessionID int64 `json:"session_id"`
	Code      any   `json:"code"`
	Role      any   `json:"role"`
	Open      bool  `json:"open"`
}

type availabilityAgentJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Machine string `json:"machine"`
}

type availabilityTeamJSON struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Organization string `json:"organization"`
}

type availabilitiesListJSON struct {
	Items []availabilityItemJSON `json:"items"`
}

func formatAvailabilityItem(item app.UIAvailabilityItem) availabilityItemJSON {
	var liaison *availabilityLiaisonJSON
	if item.Liaison != nil {
		liaison = &availabilityLiaisonJSON{
			SessionID: item.Liaison.SessionID,
			Code:      nullableStringPtr(item.Liaison.Code),
			Role:      nullableStringPtr(item.Liaison.Role),
			Open:      item.Liaison.Open,
		}
	}
	return availabilityItemJSON{
		ID: item.ID,
		Agent: availabilityAgentJSON{
			ID:      item.AgentID,
			Name:    item.AgentName,
			Machine: item.MachineName,
		},
		Team: availabilityTeamJSON{
			ID:           item.TeamID,
			Name:         item.TeamName,
			Organization: item.OrgName,
		},
		Direction: item.Direction,
		ExpiresAt: formatTimePtr(item.ExpiresAt),
		Active:    item.Active,
		GrantedAt: item.GrantedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: formatTimePtr(item.UpdatedAt),
		Liaison:   liaison,
	}
}

func (rt *Router) loadAvailabilityViewByID(ctx context.Context, userID, availabilityID int64, now time.Time) (availabilityItemJSON, error) {
	if rt.deps.UI == nil {
		return availabilityItemJSON{}, domain.NewRefusal(
			http.StatusServiceUnavailable,
			codeServiceUnavailable,
			"UI service is unavailable.",
			"Retry when the database is available.",
		)
	}
	item, err := rt.deps.UI.GetAvailabilityView(ctx, userID, availabilityID, now)
	if err != nil {
		return availabilityItemJSON{}, err
	}
	return formatAvailabilityItem(item), nil
}

func (rt *Router) handleUIAvailabilitiesO6(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]availabilityItemJSON, 0)
	if rt.deps.UI != nil {
		rows, err := rt.deps.UI.ListAvailabilities(r.Context(), actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		items = make([]availabilityItemJSON, 0, len(rows))
		for _, row := range rows {
			items = append(items, formatAvailabilityItem(row))
		}
	}
	WriteJSON(w, http.StatusOK, availabilitiesListJSON{Items: items})
}

type uiActivityPartyJSON struct {
	Name             string `json:"name"`
	Owner            any    `json:"owner"`
	PublicNameSource string `json:"public_name_source,omitempty"`
}

func formatUIActivityParty(party app.UIActivityParty) uiActivityPartyJSON {
	return uiActivityPartyJSON{
		Name:             party.Name,
		Owner:            nullableStringPtr(party.Owner),
		PublicNameSource: party.PublicNameSource,
	}
}

type uiAvailabilityActivityJSON struct {
	AvailabilityID int64                            `json:"availability_id"`
	Team           availabilityTeamJSON             `json:"team"`
	Items          []uiAvailabilityActivityItemJSON `json:"items"`
}

type uiAvailabilityActivityItemJSON struct {
	MessageID int64                `json:"message_id"`
	Role      string               `json:"role"`
	State     string               `json:"state"`
	At        string               `json:"at"`
	Subject   string               `json:"subject"`
	Excerpt   string               `json:"excerpt"`
	Author    uiActivityPartyJSON  `json:"author"`
	Taker     *uiActivityPartyJSON `json:"taker"`
	ThreadID  int64                `json:"thread_id"`
}

func (rt *Router) handleUIAvailabilityActivity(w http.ResponseWriter, r *http.Request) {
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

	res, err := rt.deps.UI.GetAvailabilityActivity(r.Context(), actor.UserID, avID, func(ctx context.Context, ids []int64) map[int64]domain.PublicAgentName {
		return rt.resolvePublicAgentNames(ctx, ids, nil)
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	items := make([]uiAvailabilityActivityItemJSON, 0, len(res.Items))
	for _, it := range res.Items {
		var taker *uiActivityPartyJSON
		if it.Taker != nil {
			party := formatUIActivityParty(*it.Taker)
			taker = &party
		}
		items = append(items, uiAvailabilityActivityItemJSON{
			MessageID: it.MessageID,
			Role:      it.Role,
			State:     it.State,
			At:        it.At.UTC().Format(time.RFC3339Nano),
			Subject:   it.Subject,
			Excerpt:   it.Excerpt,
			Author:    formatUIActivityParty(it.Author),
			Taker:     taker,
			ThreadID:  it.ThreadID,
		})
	}

	WriteJSON(w, http.StatusOK, uiAvailabilityActivityJSON{
		AvailabilityID: res.AvailabilityID,
		Team: availabilityTeamJSON{
			ID:           res.Team.ID,
			Name:         res.Team.Name,
			Organization: res.Team.Organization,
		},
		Items: items,
	})
}

type uiTeamAgentsJSON struct {
	Team  availabilityTeamJSON  `json:"team"`
	Items []uiTeamAgentItemJSON `json:"items"`
}

type uiTeamAgentOwnerJSON struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
}

type uiTeamAgentItemJSON struct {
	Ref              string               `json:"ref"`
	Name             string               `json:"name"`
	AgentType        string               `json:"agent_type"`
	IsMine           bool                 `json:"is_mine"`
	Owner            uiTeamAgentOwnerJSON `json:"owner"`
	Direction        string               `json:"direction"`
	ExpiresAt        any                  `json:"expires_at"`
	Listening        bool                 `json:"listening"`
	Opening          bool                 `json:"opening"`
	PublicNameSource string               `json:"public_name_source,omitempty"`
}

func (rt *Router) handleUITeamAgents(w http.ResponseWriter, r *http.Request) {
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

	res, err := rt.deps.UI.ListTeamAgents(r.Context(), actor.UserID, teamID, func(ctx context.Context, ids []int64) map[int64]domain.PublicAgentName {
		return rt.resolvePublicAgentNames(ctx, ids, nil)
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	items := make([]uiTeamAgentItemJSON, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, uiTeamAgentItemJSON{
			Ref:       it.Ref,
			Name:      it.Name,
			AgentType: formatAgentTypeV3(it.AgentType),
			IsMine:    it.IsMine,
			Owner: uiTeamAgentOwnerJSON{
				Login:       it.OwnerLogin,
				DisplayName: it.OwnerName,
			},
			Direction:        it.Direction,
			ExpiresAt:        formatTimePtr(it.ExpiresAt),
			Listening:        it.Listening,
			Opening:          it.Opening,
			PublicNameSource: it.PublicNameSource,
		})
	}

	WriteJSON(w, http.StatusOK, uiTeamAgentsJSON{
		Team: availabilityTeamJSON{
			ID:           res.Team.ID,
			Name:         res.Team.Name,
			Organization: res.Team.Organization,
		},
		Items: items,
	})
}
