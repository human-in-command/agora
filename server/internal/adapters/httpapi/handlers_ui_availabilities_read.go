package httpapi

import (
	"context"
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func formatAvailabilityItem(item app.UIAvailabilityItem) map[string]any {
	var liaison any
	if item.Liaison != nil {
		liaison = map[string]any{
			"session_id": item.Liaison.SessionID,
			"code":       nullableStringPtr(item.Liaison.Code),
			"role":       nullableStringPtr(item.Liaison.Role),
			"open":       item.Liaison.Open,
		}
	}
	return map[string]any{
		"id": item.ID,
		"agent": map[string]any{
			"id":      item.AgentID,
			"name":    item.AgentName,
			"machine": item.MachineName,
		},
		"team": map[string]any{
			"id":           item.TeamID,
			"name":         item.TeamName,
			"organization": item.OrgName,
		},
		"direction":  item.Direction,
		"expires_at": formatTimePtr(item.ExpiresAt),
		"active":     item.Active,
		"granted_at": item.GrantedAt.UTC().Format(time.RFC3339Nano),
		"updated_at": formatTimePtr(item.UpdatedAt),
		"liaison":    liaison,
	}
}

func (rt *Router) loadAvailabilityViewByID(ctx context.Context, userID, availabilityID int64, now time.Time) (map[string]any, error) {
	if rt.deps.UI == nil {
		return nil, domain.NewRefusal(
			http.StatusServiceUnavailable,
			codeServiceUnavailable,
			"UI service is unavailable.",
			"Retry when the database is available.",
		)
	}
	item, err := rt.deps.UI.GetAvailabilityView(ctx, userID, availabilityID, now)
	if err != nil {
		return nil, err
	}
	return formatAvailabilityItem(item), nil
}

func (rt *Router) handleUIAvailabilitiesO6(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.UI != nil {
		rows, err := rt.deps.UI.ListAvailabilities(r.Context(), actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		items = make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			items = append(items, formatAvailabilityItem(row))
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func formatUIActivityParty(party app.UIActivityParty) map[string]any {
	out := map[string]any{
		"name":  party.Name,
		"owner": nullableStringPtr(party.Owner),
	}
	if party.PublicNameSource != "" {
		out["public_name_source"] = party.PublicNameSource
	}
	return out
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

	items := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		var taker any
		if it.Taker != nil {
			taker = formatUIActivityParty(*it.Taker)
		}
		items = append(items, map[string]any{
			"message_id": it.MessageID,
			"role":       it.Role,
			"state":      it.State,
			"at":         it.At.UTC().Format(time.RFC3339Nano),
			"subject":    it.Subject,
			"excerpt":    it.Excerpt,
			"author":     formatUIActivityParty(it.Author),
			"taker":      taker,
			"thread_id":  it.ThreadID,
		})
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"availability_id": res.AvailabilityID,
		"team": map[string]any{
			"id":           res.Team.ID,
			"name":         res.Team.Name,
			"organization": res.Team.Organization,
		},
		"items": items,
	})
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

	items := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		entry := map[string]any{
			"ref":        it.Ref,
			"name":       it.Name,
			"agent_type": formatAgentTypeV3(it.AgentType),
			"is_mine":    it.IsMine,
			"owner": map[string]any{
				"login":        it.OwnerLogin,
				"display_name": it.OwnerName,
			},
			"direction":  it.Direction,
			"expires_at": formatTimePtr(it.ExpiresAt),
			"listening":  it.Listening,
			"opening":    it.Opening,
		}
		if it.PublicNameSource != "" {
			entry["public_name_source"] = it.PublicNameSource
		}
		items = append(items, entry)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"team": map[string]any{
			"id":           res.Team.ID,
			"name":         res.Team.Name,
			"organization": res.Team.Organization,
		},
		"items": items,
	})
}
